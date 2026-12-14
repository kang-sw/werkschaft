---
title: "리뷰 스윕 결함 보수: wsi18n 누락 키 11개 언어 보강 및 보관 리드 메일 감시 백오프 복구"
related:
  261214-feat-remote-chat-pwa-readability-and-ws-view: F1 introduced by 3f9e23a822
  261214-feat-subagent-mail-debounce-and-batch-deprecation: F2 introduced by 0e22761964
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2431c37a95ac5e6c
sage-review-completeness-reviewed: 2431c37a95ac5e6c
completed: 2026-12-14
---

# Immediate Sweep Repair: Missing wsi18n Key and Lead Mail Watch Zero-Progress Backoff

## Background

The immediate watermark review sweep over `cd2e2834007522922b4e7b43cee4af6652043538..2074720339c190d68c1827815ce45dd4911cb498` (`review-paths/ee5836cc-01-findings.md`) returned `outcome: fix` with two blocking findings:

1. **F1 (Critical — `lite all` suite failure):** `agents-plugin-tool/frontend/src/remote-chat/ui-chat.ts:187` calls `t("인터랙티브 카드")` (defined in `ui-strings.ts:21` as `"Interactive card"`), but `js.remote.text.인터랙티브 카드` is missing from `agents-plugin-tool/internal/wsi18n/tables/en.json` and all 10 sibling locale tables (`3f9e23a822`), causing `TestEveryUsedKeyIsInTheEnglishTable` in `internal/wsi18n` to fail reproducibly.
2. **F2 (Important — performance regression in `lead_mail.go`):** Commit `0e22761964` changed `pause()` (`agents-plugin-tool/internal/mcp/lead_mail.go:146-163`) to return early on every process-wide `wakeHard` and unpaced `wakeNudge`. When a watched conversation cannot claim queued mail (notably an archived/hidden lead whose `mailChanged` returns early on `c.hidden` at `internal/wsagent/runner_conv_input.go:23-26`, while `setHidden` keeps the watch alive and `parkEligibleLocked` excludes hidden conversations), the watch loses its `leadMailRetryBackoff` (10s / 0.1 Hz) and re-executes `wsmailbox.Wait`, `signalMail`, conversation-loop wake, and (while debounced) `PeekMailSenders` on every daemon-wide mailbox wake without bound.

## Decisions

- **Autonomous immediate-sweep repair contract (`/lead-review` `### Immediate sweep`):** Fix both F1 and F2 cleanly in one bounded ticket executed by `ticket-worker-elevated` (required by Delegation Gate because F1 spans 11 locale tables and F2 changes concurrency/watch-loop wake arbitration across 2–4 Go files), then run targeted repair-diff re-review against `ee5836cc-01-findings.md` and close the claimed review slice.
- **F1 fix contract (11 i18n JSON tables, zero frontend/asset churn):**
  - Add `"js.remote.text.인터랙티브 카드": "Interactive card"` to `agents-plugin-tool/internal/wsi18n/tables/en.json`.
  - Add accurate non-empty localized translations (no placeholders, matching `TestOtherTablesHoldEveryEnglishKey`, `TestOtherTablesHoldOnlyEnglishKeysAndNames`, and `TestPlaceholdersMatchEnglish` in `internal/wsi18n/keys_test.go`) to all 10 sibling locale tables: `de.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`.
  - No frontend source edit or `frontend/build.mjs` / `generate-package-assets.py` regeneration is required (tables ship via Go `//go:embed tables/*.json` in `internal/wsi18n/i18n.go:31-32`).
- **F2 fix contract (`lead_mail.go` zero-progress backoff + paced wake):**
  - Pace wake-driven pause early-exits to `wsmailbox.WakeNudgeInterval` (1s) instead of waking on every unpaced hub `Nudge()`/`Wake()`.
  - Distinguish deliberate deferral (conversation armed child-mail debounce via `runner_mail_debounce.go`) from inability to claim (hidden/archived lead returning early on `c.hidden` in `runner_conv_input.go:23-26`) — via the optional deferral-aware watch method of decision (01), installed at `internal/wsagent/runner_conversation.go:469` — so wake early-exit is armed **only** when debounce/deferral is active, while hidden/unable-to-claim watches retain the full `leadMailRetryBackoff` (10s) zero-progress backoff.
  - Preserve legitimate wake-during-debounce and wake-in-changed-pause-gap delivery semantics (`lead_mail_peek_test.go:167,225`, extending the test hooks to the deferral-aware method of decision (01); the `changed` signature stays unchanged).
  - Add a deterministic regression test proving an archived/hidden lead watch with queued mail does **not** invoke `changed()` on repeated daemon-wide `wswake.Mailbox` `Wake()`/`Nudge()` bursts.
- **(01) F2 deferral signal: optional deferral-aware watch method over changing the `changed` callback contract.** Add an optional method on `LeadMailbox` (e.g. `WatchDeferring(root, key string, changed func(), deferring func() bool) (stop func())`) declared as an optional `wsagent` interface resolved by type assertion, following the `MailPeeker` (`runner_mail_debounce.go:21`) / `DrainRingOrdered` (`runner_conv_input.go:41-43`) precedent; `runner_conversation.go:469` passes a predicate built on `c.mailDebounce.armed` (the existing `atomic.Bool` already mirrored for readers outside the loop, `runner_mail_debounce.go:39-42`) together with a peek-in-progress flag (Phase 1 step 2) and falls back to plain `Watch` otherwise, in which case wakes never end the backoff. `pause()` evaluates `deferring()` at wake time (not at pause entry), so a debounce armed by the loop after the asynchronous `c.signalMail` (`runner_conv.go:748-753`) still honors wakes, and a wake seen while `deferring()` is false keeps waiting the remaining `leadMailRetryBackoff` without calling `changed()`. A hidden/archived lead never arms the debounce (`mailChanged` returns on `c.hidden` before `holdChildMail`), so it keeps the full 10s backoff. Rejected: changing `changed` to return a hint - `signalMail` only enqueues to `c.mailC`, so its return cannot report the loop's later debounce decision, and every `LeadMail` fake would change.
- **(02) F2 wake pacing: both `Wake()` and `Nudge()` paced, leading edge immediate.** While `deferring()` is true, the first hard or nudge wake ends `pause()` at once if at least `wsmailbox.WakeNudgeInterval` passed since the last wake-driven recheck; wakes inside the interval collapse into one trailing recheck at its end (matching `WaitOptions.Wake`'s nudge pacing, `wait.go:107-111,129-131`). Hard wakes are paced too over Wait's immediate-hard semantics - `wswake.Mailbox.Wake()` fires on every in-process mail send daemon-wide (`agent_report.go:42`, `agent_tools.go:454`, `collection_mail.go:28`), so it is as unscoped as a nudge here, while the leading edge keeps a parent's first `turn_done` report wake prompt. Test clocks are injected (no real sleeps).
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

## Prior Decisions

- 261214-feat-subagent-mail-debounce-and-batch-deprecation (2026-12-14, Decisions): "Wake LeadMailbox.watch (agents-plugin-tool/internal/mcp/lead_mail.go:164-175) on m.wake while parked in pause(leadMailRetryBackoff, w.claimed) (10s) so an agent:<id> turn_done report..." — bearing: constrains
- 3f9e23a822 (2026-12-14, commit): "Agent messages split into prose bubbles and sandboxed ws:view slots inside one row (one head/receipt); human messages stay one bubble." — bearing: supports
- 616b252f8a (2026-12-14, commit): "A restarted processless non-durable child with saved HeldTurn and an unread <ws:exec> notice only in c.inbox (heldExec > 0 from refreshHeld) previously would not call signalInbox/kick at startup..." — bearing: supports
- 1cd4b9ab89 (2026-12-14, commit): "recordCapAbortFence now claims held mail (bypass+noKick, stopping the debounce) before snapshotting, so it is dropped as stale pre-abort mail, matching pre-debounce semantics." — bearing: constrains
- 04593eed5f (2026-12-14, commit): "Owner standing auto-merge directive (3788)=a on develop; T0 in-memory runtime hold/delivery ordering fix with zero on-disk/MCP/wire schema changes." — bearing: supports
- 8cf9f0068e (2026-11-16, commit): "I12: the five-minute wake backstop is appropriate only while waiting for unobserved arrivals. Once mail is observed but a claim fails or is folded away, the lead watch retries after ten seconds." — bearing: constrains
- 261110-feat-ws-dashboard-headless-lead-sessions (2026-11-11, commit): "mailbox.recv's drain moved into Server.claimMail (queues, correspondents, history) and both callers use it, so a claim by either is gone for the other; the recv handler keeps its own..." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsi18n/tables/` (11 locale JSON files), `agents-plugin-tool/internal/mcp/lead_mail.go`, `lead_mail_test.go`, `lead_mail_peek_test.go`, `agents-plugin-tool/internal/wsagent/` |
| scope.surface | cross-module | `internal/mcp` `LeadMailbox.watch` coordinates with `internal/wsagent` `runner_conversation.go:469` / `runner_conv_input.go:23-29`; `internal/wsi18n` embedded tables serve `remote-chat` |
| scope.new_public_symbol | yes | F1 adds only a JSON table key; F2 adds one exported optional `LeadMailbox` watch method plus its `wsagent` optional interface (decision (01)) |
| scope.new_type_contract | yes | Optional `wsagent` interface beside `LeadMail` (MailPeeker-style type assertion); `LeadMail.Watch` (`runner.go:101`) signature unchanged (decision (01)) |
| scope.test_surface | existing | `internal/wsi18n/keys_test.go`, `internal/mcp/lead_mail_test.go`, `internal/mcp/lead_mail_peek_test.go`, `internal/wsagent/visibility_test.go`, `runner_mail_debounce_test.go` |
| complexity.reuse_points | confirmed | Reuses `internal/wsi18n/i18n.go` embedded tables, `LeadMailbox.watch`, `wsmailbox.WakeNudgeInterval` (`wait.go:111`), `holdChildMail` (`runner_mail_debounce.go:69-95`), and `mailChanged` |
| complexity.side_effect_risk | moderate | F2 modifies concurrent mail-watch pause, `wswake.Hub` wakeup pacing, and `conv.loop` signaling without regressing debounce delivery |
| risk.correctness | moderate | Must keep hidden/unclaimable watches on 10s `leadMailRetryBackoff` while preserving wake-during-debounce and changed-to-pause gap wakes (`lead_mail_peek_test.go:167,225`) |
| risk.fit | moderate | Spans `internal/mcp` watch loop and `internal/wsagent` (`runner_conversation.go`, `runner_conv_input.go`) plus test fakes implementing `LeadMail.Watch` |
| risk.test | moderate | Requires deterministic fake-clock/event-driven concurrency tests under `testing.md` for hidden-lead `Wake()`/`Nudge()` bursts plus `wsi18n` parity tests |
| risk.security_or_contract | low | T0 internal i18n table entry and daemon mail-watch pacing fix; no wire protocol, auth, or store schema changes |

## Phases

### Phase 1: Fix wsi18n Key Parity (F1) and Lead Mail Zero-Progress Backoff (F2)

1. **F1 — Complete 11-locale `wsi18n` table entries:**
   - Add `"js.remote.text.인터랙티브 카드"` with `"Interactive card"` in `en.json` and natural translations in `de.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json` (`"인터랙티브 카드"`), `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`.
2. **F2 — Restore zero-progress backoff and pace wake early-exits:**
   - Update `agents-plugin-tool/internal/mcp/lead_mail.go` (and its sole production caller `agents-plugin-tool/internal/wsagent/runner_conversation.go:469`, which installs the deferral-aware watch of decision (01)) so:
     - Zero-progress watches that cannot claim mail (hidden/archived leads) do not break out of `leadMailRetryBackoff` on daemon-wide `Wake()`/`Nudge()` events.
     - Watches with active deliberate deferral (child-mail debounce) pace wake-driven rechecks to `wsmailbox.WakeNudgeInterval` (1s) while keeping wake-in-gap responsiveness for real non-debounced mail arrivals.
     - Mechanism per decisions (01)/(02): the runner installs the watch through the optional deferral-aware method with a predicate over `c.mailDebounce.armed` and the `deciding` flag below (falling back to `Watch` when the `LeadMail` lacks it); `pause()` evaluates the predicate when a wake arrives and keeps waiting the remaining backoff when it reports false.
     - Close the peek-to-arm window: `holdChildMail` peeks (`runner_mail_debounce.go:77-93`) before `armed.Store(true)`, so a senderless `turn_done` wake landing in between would be dropped by a `deferring()==false` pause and wait out the 5s debounce. Add a separate loop-written `atomic.Bool` (e.g. `deciding`) set before the peek and cleared once `holdChildMail` returns, and make the predicate `armed || deciding`; `armed` keeps its existing meaning for its other readers (expiry, worktree release). Hidden leads still return before `holdChildMail` and never set either flag.
     - Test seam: `pause()` takes its timer/clock from an injectable test-only field on `LeadMailbox` (default real timer) plus a test-only hook fired whenever `pause()` consumes a wake (ignored or honored), in the style of `parkedStopWaitHook`, so tests wait on events rather than wall time.
   - Move `TestLeadMailboxWatchWakesDuringPauseWithoutClaim` and `TestLeadMailboxWatchKeepsWakeFiredInChangedPausegap` (`lead_mail_peek_test.go:166,222`), which rely on wakes ending a plain-`Watch` pause, onto the deferral-aware method with `deferring` reporting true; check the other `Watch` users (`whiteboard_nudges_test.go:361`, `session_lifecycle_test.go:91`, `lead_mail_test.go:155,217`) for the same dependence and adjust them likewise.
   - Update/add tests in `internal/mcp/lead_mail_test.go`, `internal/mcp/lead_mail_peek_test.go`, and `internal/wsagent/` covering:
     - Archived/hidden lead with queued mail stays backed off under repeated `wswake.Mailbox` `Wake()`/`Nudge()` bursts (zero extra `changed()` invocations during backoff).
     - Active debounced parent still wakes promptly (paced) when non-debounced mail arrives or debounce expires.
     - Wake arriving in the gap between `changed()` and `pause()` is not lost while `deferring()` reports true (debounce armed); with `deferring()` false the wake stays ignored until the backoff ends.
     - A wake landing while `holdChildMail` is between its peek and arming the debounce still ends the pause (the `deciding` flag).
3. **Verification (`w5090`):**
   - `go vet ./...`
   - `go test -race -count=1 ./internal/wsi18n`
   - `go test -race -count=1 ./internal/mcp -run 'TestLeadMailbox|TestWatchParked'`
   - `go test -race -count=1 ./internal/wsagent -run 'Test.*Mail|Test.*Debounce|Test.*Hidden'`
   - Run `CI_TEST_SHARD_PREPARED_ASSETS=1 bash agents-plugin-tool/scripts/ci-test-shard.sh verify` and targeted `lite all` check (`bash agents-plugin-tool/scripts/ci-test-shard.sh lite all`; noting environmental `.git` worktree pointer limitation for `wsgit`/`gitbatch` on `w5090` if applicable).

### Result (d0f48d7fe3) - 2026-12-14

**Landed** (`7332f9504a..d0f48d7fe3`):

- `1bfd2f27c1`: spine `wsagent.DeferringWatcher` (`internal/wsagent/runner_mail_debounce.go`), an optional `LeadMail` extension resolved by type assertion, per decision (01). The `LeadMail.Watch` signature is unchanged.
- `c4744c9e00` (F1): `js.remote.text.인터랙티브 카드` added in sorted position to all 11 `internal/wsi18n/tables/*.json` files: en `Interactive card`, de `Interaktive Karte`, es `Tarjeta interactiva`, fr `Carte interactive`, it `Scheda interattiva`, ja `インタラクティブカード`, ko `인터랙티브 카드`, pt-BR `Cartão interativo`, ru `Интерактивная карточка`, zh-Hans `交互式卡片`, zh-Hant `互動式卡片`. No frontend or asset churn.
- `b87df4d889` (F2, `internal/mcp`):
  - `LeadMailbox.WatchDeferring` added; `Watch` calls it with `deferring == nil`.
  - The post-`changed` backoff ends on a claim or the 10s timer. A hard wake or nudge ends it only while `deferring()` is true at wake time. The leading edge is immediate once `WakeNudgeInterval` has passed since the last wake-driven recheck. Wakes inside the interval collapse into one trailing recheck.
  - An ignored wake leaves the remaining backoff running. The unreadable-store retry still ignores wakes.
  - Test-only seams `pauseNow`, `pauseTimer` and `pauseWakeHook` are nil in production.
  - `lifecycleObservedMail` overrides `WatchDeferring` too, because it embeds `*LeadMailbox`.
  - The two wake tests at `lead_mail_peek_test.go:167,225` moved onto `WatchDeferring(deferring=true)`.
  - New fake-clock tests cover: a hidden lead under wake bursts (plain `Watch` and `deferring=false`), wake pacing (leading and trailing edges), `deferring` evaluated at wake time, and a gap wake ignored when not deferring.
- `d0f48d7fe3` (F2, `internal/wsagent`):
  - New loop-written `mailDebounce.deciding` flag, set across `holdChildMail`'s peek. The predicate `mailDeferring()` reads `deciding || armed`, loading `deciding` first, so the peek-to-arm window cannot read false twice.
  - `startConvWithCursor` installs `WatchDeferring` when the mailbox supports it, otherwise `Watch`.
  - New tests cover: installation and fallback, the predicate tracking arm/flush/fire, the predicate true during the peek, and an archived lead's predicate staying false.

**Verification** (w5090):

- `go vet ./...`: pass.
- `go test -race -count=1 ./internal/wsi18n`: ok.
- `go test -race -count=1 ./internal/mcp -run 'TestLeadMailbox|TestWatchParked|TestLifecycle'`: ok.
- `go test -race -count=1 ./internal/wsagent -run 'Test.*Mail|Test.*Debounce|Test.*Hidden'`: ok.
- Each new test passes when run alone; the leaves ran these.
- `ci-test-shard.sh verify`: OK. With `CI_TEST_SHARD_PREPARED_ASSETS=1` it aborted on the missing prepared asset `wspackage/generated/wsflow/runtime.json`, because assets are not prepared on w5090.
- `ci-test-shard.sh lite all`: the wsi18n failure is gone. The remaining failures are outside this diff:
  - `wsgit` `TestCommitMessageTrailers` and `gitbatch` `TestBoundStopsGitDescendantHoldingPipes`: the synced copy's worktree `.git` pointer does not resolve on w5090.
  - `wsdashboard` `TestBoardJSONGoldenParity` (stale golden) and `TestAssembleDashboardScriptsUTF16SourceMap` (frontend file count 153 vs 154): this diff touches no frontend or wsdashboard file.
  - `TestTrackerScrollSchedulerVM` failed in the sweep but passes when run alone.
- 0 warnings.

**Review** (lite):

- `code-review-lite`: clean (`review-paths/90ff6895-01-findings.md`).
- `code-review-performance:medium`: clean (`review-paths/0d635a06-01-findings.md`).
