---
title: 러버스탬프 인라인 배치 · 채팅 시스템 메시지(러버스탬프·크론·알람·SystemNotice) 특수 렌더링
related:
  261228-feat-wb-topic-header-rubber-stamp-icon: related (topic header rubber-stamp control, already inline)
  261231-feat-wb-overview-card-rubber-stamp-highlight: related (Overview card rubber-stamp indicator, already inline)
  261122-feat-ws-cron-scheduled-prompts: related (origin of <ws:cron> prompt envelope)
  261109-feat-ws-dashboard-subagent-badge: related (origin of .cbadges seam grid and .sbwrap)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7e9d50e7c3c7cd91
sage-review-completeness-reviewed: 7e9d50e7c3c7cd91
promoted: 2026-12-31
completed: 2027-01-01
---

# Inline Composer Rubber-Stamp Pills and Special Rendering for Delivered System Messages

## Background

Read-only source audits identified two user-visible dashboard UI and rendering gaps:

1. **Pending composer rubber-stamp pills consume a standalone row (and keep stale staged titles):**
   - Whiteboard topic headers (`agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:44`, `page-sticky.css:76-95`) and Overview cards (`agents-plugin-tool/internal/wsdashboard/assets/overview-cards.js:559-575`, `dashboard-overview.css:29-52`) already render rubber-stamp indicators inline with no dedicated row.
   - In the chat composer (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:79`), pending staged rubber-stamp capsules (`.rs-cap`) currently render inside `#cchips` (`dashboard-composer.js:166-179,560-641,740`). Because `#composer.composer` is a vertical flex column (`dashboard-composer.css:2`) and compact mode allocates a full-width `"chips chips"` grid track whenever direct-child `.cchips` is unhidden (`dashboard-compact-composer.css:135-149`), staging even a single rubber-stamp action opens a standalone row above `#ctext`.
   - Meanwhile, composer status badges (`[⏱]`, `[🤖]`, `[>_]`, `[⏰]`, `[▶]`) sit in the floating top seam strip `#composer > .cbadges > .sbwrap` (`dashboard-composer.css:14-19`, `dashboard-rail-leads.css:209-211`, `dashboard-compact-composer.css:36-40`).
   - Additionally, board sync refreshes held-chip titles and header buttons but does not refresh already-staged action titles (`dashboard-composer.js:124-164`).

2. **Six daemon/system message categories currently leak into delivered chat as raw English user bubbles (plus `[ws call_user]` wake detail loss):**
   - Held inbox entries already carry typed `StagedActions` (`agents-plugin-tool/internal/wsinbox/inbox.go:176-188,200`) and render localized `.rs-cap` pills (`wsdashboard/pageview_inbox.go:41,72`, `dashboard.tmpl:502`), and optimistic outbox JS renders localized pills (`dashboard-composer-delivery.js:172`).
   - On delivery, however, `wsagent/exec_notice.go:14-30,55-78` only separates parseable `Exec` envelopes into `KindWake` (`wslive.RingWake`) and omits `Entry.StagedActions` from `livePart` and flattens every other `livePart` — including `SystemNotice: true` — into plain `KindUser` (`wslive.RingUser`) without provenance metadata (`wslive/ring.go:22-29,63-128`, `wslive/state.go:85-230`).
   - Six confirmed producer paths leak as raw English user bubbles in delivered chat:
     1. **Delivered rubber-stamp ON/OFF** (`wsinbox/staged_action.go:53-74`, appended at `wsinbox/inbox.go:403-405`; note `staged_action.go:47`: `RequestLine` is produced before knowing whether the action applied, so delivered UI must show requested/toggled state rather than claiming guaranteed commit).
     2. **Cron triggers** (`<ws:cron id="..." name="..." at="...">prompt</ws:cron>`, `wsinbox/cron.go:42-49`, `wsagent/cron_seams.go:111`, preserved verbatim by `wsinbox/user_message.go:85-108` while `pageview_inbox_parse.go:216-247` only splits exec envelopes).
     3. **Alarm verification steers** (`<ws:alarm-check>...</ws:alarm-check>`, `wsalarm/watcher.go:337-345`, delivered by `DeliverAlarmCheck` at `wsagent/alarms.go:84-103` via `takeSteer` -> `userEvents` at `wsagent/children.go:742-749`, `exec_notice.go:92-96`, which records `KindUser` with `OriginWhiteboard` and no dedicated parser branch).
     4. **Quota auto-resume** (`[system] Your previous turn stopped because the provider's usage limit was reached, ...`, `wsagent/quota_continuation.go:71-75,480`).
     5. **Answer-check nudges** (`Dashboard answer check: the owner's answers to %s reached you, ...`, `wsdashboard/ack_check.go:73,77,384`).
     6. **Capability grant notices** (`Capability grant %s: ...`, `wsagent/capability_grant.go:549,565`, `runner_operations.go:329-333`, already marking `wsinbox.Entry.SystemNotice: true` at `inbox.go:243-249`, dropped by `liveEvents`).
   - In addition, **`[ws call_user]` command completion wakes** (`wsdashboard/user_alert_command.go:123-144,167-176`, `composer_exec_run.go:380`) already render as typed `background_exit` wake rows rather than user bubbles, but their `[ws call_user]` prose framing prevents the strict dashboard exec-notice grammar (`wsdashboard/exec_notice.go:54-62`) from producing structured exec cards. Inline-completed commands additionally use a different inner receipt grammar (`composer_exec_run.go:391-422`); generic wake expansion still retains their text.
   - **Already handled (do not rewrite):** `<wb:answers>`, `<wb:mention>`, `<wb:close-request>`, `<wb:selection>`/`<wb:comment>`, web picks/consoles, `<ws:capture>`, `<ws:voice-input>`, `<ws:ucmd>`, `<ws:ucmd-add>`, attachments, `!bash`, slash commands, `<ws:exec>`, `[ws mailbox]`/child reports/system mail (`conversation_presentation.go:16-31`, `dashboard.tmpl:550,565`), and model-only inputs (`<ws-restore>`, `<ws-advisory>`, `<ws-router>`, `<ws-ambient>`, standalone compaction/recovery continuations).

## Decisions

- **(10867) Inline composer placement in `.cbadges > .sbwrap` + stale staged-title sync fix:** Move pending staged composer rubber-stamp pills (`.rs-cap`) from `#cchips` into the top status badge strip (`#composer > .cbadges > .sbwrap`, alongside `[⏱][🤖][>_][⏰][▶]`) so staging a rubber-stamp toggle does not open a standalone row above `#ctext`, including narrow-width length caps + full-title tooltip + `×` dismiss + exec HUD width calculation & resize tracking + compact mode parity + refreshing already-staged action titles on board sync.
  - Rejected: Keeping `.rs-cap` inside `#cchips` (still allocates a standalone row whenever no other chips are attached); moving to footer `.cfoot` (congested, and compact footer clips overflow at fixed 24px `nowrap`).
- **(10868) Chat special-rendering scope (all 6 confirmed raw leaks + `call_user` wake detail polish):** Deliver special chat rendering for all 6 confirmed T0 raw user-bubble leaks — delivered rubber-stamp ON/OFF, `<ws:cron>`, `<ws:alarm-check>`, quota auto-resume, answer-check nudge, and capability grant notice — plus `[ws call_user]` command-completion wake exec-detail polish.
  - Rejected: Restricting scope to 2 targets (rubber-stamp + `<ws:cron>`) or splitting cron/system messages into a separate follow-up.
- **(10869) Borderless tonal system/capsule style + strict display-only legacy history fallback:** Render delivered rubber-stamp and system messages as borderless tonal system/capsule rows following `ai-docs/manuals/dashboard-style.md` (visually distinct from user chat bubbles; delivered rubber-stamp capsules indicate requested/toggled state without claiming guaranteed commit), AND include strict display-only legacy matchers so existing raw English chat history also renders cleanly without granting approval authority or misclassifying ordinary user prose.
  - Rejected: Applying special rendering only to new T0 structured-metadata turns (plus explicit XML tags) and leaving existing raw English chat history untouched.
- **(10870) Skip `/lead-mockup`; single 2-Phase `feat` ticket:** Skip `/lead-mockup` (reusing existing borderless tonal tokens) and deliver as one 2-Phase `feat` ticket: Phase 1 covers composer rubber-stamp inline placement + delivered rubber-stamp capsule rendering; Phase 2 covers `<ws:cron>`, `<ws:alarm-check>`, the 3 `SystemNotice` leaks, and `[ws call_user]` wake exec-detail polish.
  - Rejected: Running `/lead-mockup` before ticketing; splitting into two separate tickets.
- **(10871) Compatibility, placement and rebuild — amended by (10879):** Preserve **T0 transparent** compatibility against `v0.57.1` (`60208b08d968`). Add zero new persisted JSON fields to `wslive.RingEntry` or unsteered `wsinbox.Entry`; keep `TestRingPerCallT0FieldSet` and its field set untouched. Keep delivered prose and existing envelopes unchanged; use strict display-only parsing and optional non-persisted in-memory/view helpers. Track this standalone ticket and require full Go rebuild + daemon reload after implementation (`live-ui-workflow.md:90-97`, `wsi18n/i18n.go:31-35,71-96`).
- **(10872) Inline subgroup and localization — amended by (10879):** Place staged `.rs-cap` pills in a dedicated inline subgroup inside `#composer > .cbadges > .sbwrap`; keep the seam single-row and visible for stamps alone, bound narrow-width overflow, protect `#ibadge`, update dismiss containment and exec HUD width/resize tracking. Retain existing held `Entry.StagedActions` handling without adding persisted fields. Delivered rows use strict display-only parsing for all six categories and optional non-persisted view helpers; do not overload host-failure `RingNotice`/`RingEntry.Notice`. Sync all new UI keys across all 11 `wsi18n` catalogs.
  - Rejected: Overloading `RingEntry.Notice`, unguarded substring/prose regex classification, or new persisted provenance fields.
- **(10873) Immediate `ready/` promotion & Home Main handoff:** Promote `261231-feat-wb-rubber-stamp-inline-and-sysmsg-render` to `ready/` (`ticket-handler` fact grounding + Sage review) and hand off to Home Main for `develop` integration and implementation dispatch.
  - Rejected: Retaining in `todo/` backlog.

- **(10879) Confirmed Option B — strict T0 and display-only parsing:** Owner board ask (10874)=a, mapped by lead digest to (10879), supersedes the persisted-field clauses of (10871)-(10872): zero new persisted JSON fields on `RingEntry` or unsteered `Entry`; leave `ring_compat_t0_test.go` and `TestRingPerCallT0FieldSet` untouched. Reuse existing held `Entry.StagedActions`, `KindWake` and trusted `exec:...` EventID classification for `call_user`. All six delivered categories use the strict parser mandated by (10869), with optional non-persisted in-memory/view helpers. Accepted trade-off: a user's verbatim copy-paste of exact daemon English strings receives the same visual display-only treatment, with zero approval/execution authority; incomplete mid-line ring truncation remains visible plain text per (10883). Existing held StagedActions is present in this checkout but was introduced after `v0.57.1`, not a field in that baseline.
  - Rejected: Option A, T2 recoverable overwrite with new persisted provenance fields and a changed field-set guard; Owner chose strict T0 instead.
- **(10880) Autonomous technical clarification — preserve runtime notice classification:** Display provenance is independent of `Entry.SystemNotice`. Keep quota auto-resume and answer-check scheduling/steer/fence behavior unchanged, retain capability-grant semantics, and leave untyped existing system notices on their safe existing presentation path. Rejected: setting `Entry.SystemNotice = true` solely to select a display style; this boolean already controls runtime admission/fences (`runner_inbox_steer.go:47,160`, `runner_conv_state.go:55,86`, `compaction_cap_fence.go:60`).
- **(10881) Autonomous technical clarification — both `call_user` completion formats:** Cover inline `composerReceipt` payloads and background-converted `[ws exec]` notices under their trusted wake classification. Rejected: only removing the `[ws call_user]` wrapper and passing every result to `parseExecNotice`; inline receipts lack its prefix/trailer (`composer_exec_run.go:391-422`, `user_alert_command.go:167-176`).
- **(10882) Acknowledged technical clarification — isolate display parsing per message, amended by (10879):** Derive display classification per parsed envelope/block from retained text; never attach one classification to a coalesced mixed user/system batch or clone it into unrelated `splitUserEntries` children. Keep `countUserEntries` and `userBlockTexts` aligned with non-user rows and copy indices. Queue, live/durable steer and recovery keep their existing text and runtime classifications; no persisted provenance propagation is required. Rejected: batch-wide classification or new persisted metadata to separate messages (`exec_notice.go:55-78`, `pageview_inbox_parse.go:209-329`).
- **(10883) Autonomous technical clarification — preserve unmatched/truncated text:** Rendering may remove only a complete exact generated directive matched to its capsule; retain unmatched prose and truncated tails visibly, including when an exact complete matched directive permits a capsule. Rejected: dropping an entire classified body when its directive cannot be matched exactly (`wslive/state.go:625-627`, `wsinbox/staged_action.go:47-74`).

## Constraints

- Confirmed (10879) preserves strict T0: zero new persisted RingEntry/unsteered Entry JSON fields, no producer-text/envelope changes, and no edits to ring_compat_t0_test.go. Exact user copies may receive identical display-only treatment with zero authority. Last settled decision ID: (10883).

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

- **Binding manuals (`AGENTS.md` `Implementation Conventions`):**
  - `ai-docs/manuals/dashboard-style.md` — borderless tonal surfaces, muted metadata, quiet `color-mix` fills, 24px compact controls, no boxy high-contrast borders/outlines.
  - `ai-docs/manuals/frontend-authoring.md` — existing JS fragments may remain JS; new independent logic belongs in TS; preserve keyed DOM, drafts, IME, selection, focus, scroll anchors; reuse `ResizeObserver` snapshots without redundant layout measurements.
  - `ai-docs/manuals/live-ui-workflow.md` — Go struct, template, and Go-embedded `wsi18n` updates require a full Go rebuild + daemon reload.
  - `ai-docs/manuals/release-compatibility.md` — preserve `T0 transparent` vs `v0.57.1` (`60208b08d968`); zero new persisted `RingEntry`/unsteered `Entry` JSON fields; keep `ring_compat_t0_test.go` untouched; never overload `wslive.RingNotice` / `RingEntry.Notice`; never inject new visible inline tags into delivered user text.
  - `ai-docs/manuals/performance.md` — keep conversation hydration, legacy display matching, and composer resize/HUD calculations bounded with zero unnecessary reflow loops or unbounded caches.
  - `ai-docs/manuals/testing.md` — unified Go waits (`wstestutil.Wait*`), condition-based Playwright waits, no new ratchet baselines, Windows parity (`TestWindowsTestStaticGuards`).
  - `ai-docs/manuals/shipped-surface-boundary.md` — all user-facing labels localized across all 11 `agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json` catalogs (`keys_test.go:381-385`); downstream-safe wording.
- **Semantic safety invariants:**
  - Delivered rubber-stamp capsules represent the user's requested/toggled staged action, NOT proof of committed board state (`wsinbox/staged_action.go:47`).
  - Legacy display-only matchers for historical `RingUser` entries are strictly presentation-only: they must NEVER grant approval/rubber-stamp authority, must match only exact producer formats (rejecting casual user mentions and malformed or near-match imitations; exact user copy-paste may receive the same visual treatment under (10879)), must strip only the matched directive line while preserving any accompanying user-typed prose verbatim, and must leave malformed XML envelopes (`<ws:cron>`, `<ws:alarm-check>`) safely as plain text.
  - Display parsing must not change `Entry.SystemNotice`, steer admission, genuine-input classification, tree-stop or cap-fence behavior; quota/answer-check keep their current boolean values, and untyped notices such as approval prompts remain safely unchanged (10880).
  - For truncated or unmatched generated directive text, preserve visible user content; no match means no text removal. A rendered capsule must not hide unmatched adjacent text (10883).
  - `.cbadges` must remain out-of-flow and strictly single-row (`nowrap`) in both full and compact modes so staged pills never shift layout or overlap the conversation pane or context bar, and `#ibadge` (stop control) remains unobstructed.
  - `DeliverAlarmCheck` lifecycle invariants (`turnAlarmCheckOnly` at `wsagent/alarms_lifecycle_test.go:70-78`) must remain intact.

## Grounded Facts

- Related-ticket status: `261228-feat-wb-topic-header-rubber-stamp-icon`, `261231-feat-wb-overview-card-rubber-stamp-highlight`, `261122-feat-ws-cron-scheduled-prompts`, and `261109-feat-ws-dashboard-subagent-badge` all resolve to `.done/` with Results; none is an unlanded prerequisite. No parent or blocker is declared.
- `v0.57.1` resolves to `60208b08d968863574000ebf7119045f79cc5710` (`git rev-parse 'v0.57.1^{commit}'`). Additive fields alone do not establish unknown-field preservation: the baseline's `wsinbox/inbox_store.go` `readEntry`/`SteerWithAdmission`/`storeRecord` read/modify/write and `wslive/ring_store.go` `CopyRingUnion`/`encodeSegmentLines` reconstruct typed entries. The implementation's T0 verification must cover affected old-writer paths, as required by (10871) and `release-compatibility.md`; confirmed (10879) removes the incompatible new persisted-field requirements. `agents-plugin-tool/internal/wslive/ring_compat_t0_test.go#L14-L48` pins the persisted field set for this reason.
- Current delivery has multiple metadata projection seams: `agents-plugin-tool/internal/wsinbox/normalize.go#L56-L66` and `#L132`, `agents-plugin-tool/internal/wsagent/exec_notice.go#L14-L78`, `runner_queued_inbox.go#L181-L203`, `runner_conv_kick_input.go#L809-L826`, and `children.go#L950-L956`. The latter two reconstruct `livePart` from only `Text` and `Exec`.
- Current quota and answer-check producers enqueue plain `Parts` without `SystemNotice` (`agents-plugin-tool/internal/wsagent/quota_continuation.go#L480`, `agents-plugin-tool/internal/wsdashboard/ack_check.go#L384`); capability notices already use the boolean marker (`agents-plugin-tool/internal/wsinbox/inbox.go#L243-L249`). Phase 2 derives display-only categories from these existing texts without changing producer admission or adding persisted subtype fields.
- The strict completion-body parser is `agents-plugin-tool/internal/wsdashboard/exec_notice.go#L54-L74`; it rejects leading prose. `wsagent/exec_notice.go#L47-L52` instead classifies a trusted `<ws:exec>` envelope into a wake, before dashboard rendering.

## Prior Decisions

- fbdceca41b (2026-12-31, commit): "Overview cards mirror data-stamp-committed/pending from the topic's own header button; closed topics are never marked." — bearing: constrains
- fbdceca41b (2026-12-31, commit): "Pending poses change without a board swap, so syncStampButtons requests one Overview refresh per pass only when a pose changes; committed changes already refresh through the board swap." — bearing: constrains
- 4851c28151 (2026-12-30, commit): "Only explicit rubber-stamp ON/OFF changed; unknown Kind and nil On keep the generic 'User requested ...' fallback." — bearing: constrains
- 4851c28151 (2026-12-30, commit): "Standing quotes are opaque text, so stored old-wording quotes stay valid without migration." — bearing: constrains
- 50c4412f81 (2026-12-14, commit): "Genuine post-abort input lifts the fence and kickInput delivers everything, so stale items ride along with the recovery turn." — bearing: constrains
- 6fe747520e (2026-12-10, commit): "Event.CompactionBytes uses the snake_case ring tag rather than Event's usual camelCase so the ring and event name the same figure identically; non-positive values are ignored by the reducer." — bearing: supports
- 8762dec822 (2026-11-25, commit): "Classify ws/exec completion and user-stop notices by trusted EventID prefix ("exec:", set only by Runner.AdmitCompletion) rather than parsing user text." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Both phases name composer assets, wsagent producers, wsinbox, wslive, dashboard hydration, and 11 wsi18n catalogs. |
| scope.surface | cross-module | agents-plugin-tool/internal/wsinbox/inbox.go#L200-L203; agents-plugin-tool/internal/wsagent/exec_notice.go#L14-L78; agents-plugin-tool/internal/wslive/state.go#L85-L230; agents-plugin-tool/internal/wsdashboard/pageview_inbox_parse.go#L209-L247. |
| scope.new_public_symbol | unknown | (10879) requires no new persisted fields; exact optional non-persisted helper/view declarations are implementation details not yet selected. |
| scope.new_type_contract | yes | Phase 1 introduces per-block display parsing results consumed by dashboard views/templates; (10879) prohibits new persisted JSON contracts. |
| scope.test_surface | existing | Existing agents-plugin-tool/internal/wsagent/exec_notice_test.go, agents-plugin-tool/internal/wsdashboard/staged_action_test.go, and agents-plugin-tool/internal/wsi18n/keys_test.go; phase verification extends their behavior coverage. |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsdashboard/pageview_inbox.go#L39-L42; agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.js#L71-L164; agents-plugin-tool/internal/wsdashboard/ack_check.go#L73-L103; agents-plugin-tool/internal/wsinbox/staged_action.go#L47-L74. |
| complexity.side_effect_risk | moderate | Composer dismiss, drafts, badge visibility and HUD geometry share existing interactive paths; liveEvents currently combines non-exec parts into one user event at agents-plugin-tool/internal/wsagent/exec_notice.go#L58-L78. |
| risk.correctness | moderate | Mixed user prose and generated directives must survive presentation; staged RequestLine precedes commit at agents-plugin-tool/internal/wsinbox/staged_action.go#L47-L74; alarm lifecycle is constrained by Phase 2. |
| risk.fit | moderate | Dedicated subgroup shares the single-row status seam with stop and exec controls; agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css#L14-L19; agents-plugin-tool/internal/wsdashboard/assets/dashboard-exec-hud-render.js#L85-L100. |
| risk.test | moderate | Two phases span delivery-text preservation, legacy parsing, 11 locale catalogs, and full/compact/narrow composer layouts; verification names Go, Node and targeted browser surfaces. |
| risk.security_or_contract | moderate | Decisions (10869), (10871)-(10872) require display-only parsing, unchanged existing wake classification, T0 against v0.57.1, and preserving host-failure Notice; agents-plugin-tool/internal/wslive/host.go#L9-L49; agents-plugin-tool/internal/wsagent/exec_notice.go#L14-L17. |

## Phases

### Phase 1: Composer Rubber-Stamp Inline Placement and Delivered Rubber-Stamp Capsule Rendering

#### Goals & Deliverables

1. **Inline composer staging inside `#composer > .cbadges > .sbwrap`:**
   - Move pending staged rubber-stamp pill (`.rs-cap`) rendering out of `#cchips` into a dedicated inline subgroup inside `#composer > .cbadges > .sbwrap` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`, `dashboard-composer.js`, `dashboard-composer.css`, `dashboard-rail-leads.css`, `dashboard-compact-composer.css`).
   - Keep `#cchips` hidden (and compact mode's `"chips chips"` grid row absent per `dashboard-compact-composer.css:135-149`) when only rubber-stamp actions are staged and no other chips are attached.
   - Update `.cbadges` visibility rules (`dashboard-composer.css:14-19`) so `.cbadges` becomes visible whenever staged rubber-stamp pills are present inside `.sbwrap`, even when all other status badges (`bgbadge`, `monbadge`, `sbadge`, `hbadge`, `cronbadge`, `ucmdbadge`) are hidden.
   - Keep `.cbadges` single-row (`nowrap`, zero vertical wrap) in both full and compact modes; constrain pill width cleanly on narrow viewports with responsive title truncation, full-title `title` tooltip, non-shrinking 16×16 `×` dismiss control, and bounded multi-stamp overflow that protects `#ibadge` stop visibility.
   - Update the delegated `×` dismiss containment guard (`dashboard-actions.js:26-27`) so removing a staged rubber-stamp pill inside `.cbadges > .sbwrap` unstages only the matching topic, persists draft state (`dashboard-drafts-store.js:504-505`, `dashboard-drafts-recovery.js:452-455`), and syncs header/Overview poses (`dashboard-composer.js:71-102`), while `#cchips` continues handling ordinary attached chips.
   - Register the staged rubber-stamp subgroup in `dashboard-exec-hud-render.js:85-100` sibling width measurement and `dashboard-exec-hud.js:180-206` resize/update triggers so `.xgroup` exec pills fold accurately around staged rubber-stamp badges.

2. **Fix stale staged-action title synchronization:**
   - Update board sync in `dashboard-composer.js:124-164` so already-staged rubber-stamp actions refresh their displayed topic title from `document.getElementById(wbTopicTarget(topic)) > .tophead > .tbar .tname` whenever the board updates (matching held-chip title refresh), while keeping wire submission unchanged (`{kind, topic, on}` at `dashboard-composer-send.js:419-421`).

3. **Delivered rubber-stamp borderless tonal capsule rendering:**
   - Under (10879), preserve existing delivered `RingUser.Text` and producer `RequestLine` bytes and all existing persisted field sets. Add zero persisted fields to `RingEntry` or unsteered `Entry`; leave `ring_compat_t0_test.go` untouched. Existing held `Entry.StagedActions` and its authority/delivery behavior stay unchanged.
   - Hydrate display-only parsed actions in `wsdashboard/pageview_inbox.go` / `pageview_inbox_parse.go` and render borderless tonal capsules in `dashboard.tmpl`, reusing `.rs-cap` tokens and localized `wsi18n` labels across all 11 catalogs. Capsules describe requested/toggled state, never guaranteed commit (`staged_action.go:47`). Optional helpers remain non-persisted.
   - Classify each parsed message block independently under (10882), including mixed coalesced `liveEvents` input (`exec_notice.go:55-78`) and `splitUserEntries` children (`pageview_inbox_parse.go:209-258`). Preserve queue/live-steer/durable-steer/recovery text; keep `countUserEntries` and `userBlockTexts` (`pageview_inbox_parse.go:269-329`) aligned with rendered non-user rows and copy-button indices.
   - Remove only a complete exact matched `RequestLine` from the displayed bubble, preserving adjacent user prose verbatim; capsule-only messages render no empty user bubble. Never rewrite stored text. Incomplete or unmatched/truncated directive tails remain visible plain text under (10883).

4. **Strict display-only parsing for new and historical delivered rubber-stamp:**
   - Use the same bounded parser for newly delivered and historical `RingUser` text, matching exact `wsinbox/staged_action.go:53-74` bracketed producer lines, including quoted/escaped topics, `User activated rubber-stamp ON`, `User deactivated rubber-stamp OFF`, and the generic `User requested ...` fallback. Cover retained older producer wording where present in history (`4851c28151` changed the ON/OFF wording without migrating stored quotes).
   - Match complete producer directives only, reject casual mentions and near-matches, and preserve unmatched prose. An exact user-authored copy is visually indistinguishable and may render as the same display-only capsule; parsing never grants approval/execution authority (10879). No new visible inline tags are inserted into delivered prose.

#### Verification (Phase 1)

- **Go unit & contract tests:**
  - `agents-plugin-tool/internal/wslive` (run existing `TestRingPerCallT0FieldSet` and divergent-union checks unchanged; verify persisted fields/text and `RingEntry.Notice` unaffected).
  - `agents-plugin-tool/internal/wsagent`: `staged_delivery_test.go`, `staged_inputs_test.go`, `router_staged_action_test.go`, `exec_notice_test.go` (existing staged authority/delivery and text survive queue/live/durable/recovery paths unchanged; no new persisted provenance).
  - `agents-plugin-tool/internal/wsinbox`: `staged_action_test.go`, `staged_fallback_test.go`, `staged_journal_test.go`.
  - `agents-plugin-tool/internal/wsdashboard`: `staged_action_test.go`, `staged_actions_test.go`, `pageview_inbox_test.go`, `pageview_conversation_test.go`, `inbox_live_render_test.go`, `exec_hud_test.go`, `hud_exec_badges_asset_test.go` (including legacy fallback, mixed user-prose + staged-action turns, and negative spoof/ordinary-prose tests, per-block classification separation, unmatched/truncated-body preservation, user-count and copy-index alignment).
  - `agents-plugin-tool/internal/wsi18n`: `keys_test.go` (11-catalog parity).
- **Browser & Node tests:**
  - `agents-plugin-tool/internal/wsdashboard/board_rubber_stamp_browser_test.go`
  - `agents-plugin-tool/internal/wsdashboard/overview_rubber_stamp_browser_test.go`
  - `agents-plugin-tool/internal/wsdashboard/compact_composer_browser_test.go`
  - `agents-plugin-tool/internal/wsdashboard/convo_composer_layout_browser_test.go`
  - `agents-plugin-tool/internal/wsdashboard/exec_hud_browser_test.go`, `exec_hud_changes_browser_test.go`, `hud_exec_badges_browser_test.go`
  - Assertions: no `#cchips` standalone row in full or compact mode when only rubber-stamp is staged; `.cbadges` visible with rubber-stamp alone; `×` dismiss works inside `.sbwrap`; narrow viewport keeps `.cbadges` single-row without overlapping chat/context bar and keeps `#ibadge` visible; multi-staged topics coexist with exec HUD folding; board title rename updates already-staged pill title; delivered rubber-stamp renders localized borderless tonal capsule (newly delivered and historical text) without falsely claiming commit and while preserving adjacent user text.

### Result (21743b84cb) - 2027-01-01

- Staged rubber stamps now share the composer status strip in full and compact views. The keyed subgroup refreshes titles and draft state, supports selective dismissal, and reserves space for the stop control and folding exec HUD. Ordinary attachments keep their chip row.
- Delivered requests use localized state labels and preserve adjacent prose, truncated lines, stream keys and copy indices. The labels describe a request without asserting that the board committed it.
- Board, Overview, compact composer, layout and exec HUD browser checks passed. The extra layout topics use a separate fixture so they cannot change the original touch target. The focused composer and HUD Node checks passed (17 tests). Delivered/history assertions passed in English and Korean across both themes.
- Strict T0 against `v0.57.1` (`60208b08d968`). Existing held actions and retained message text supply the view. No persisted fields were added to `RingEntry` or unsteered `Entry`. The unchanged field-set and divergent-union tests passed. Old writers have no new provenance field to discard.

### Phase 2: Special Rendering for Cron, Alarm-Check, SystemNotice Leaks, and `call_user` Wake Detail

Sequentially builds on Phase 1's per-block display-only parser/view helpers and borderless tonal capsule rendering, with unchanged persisted field sets under (10879).

#### Goals & Deliverables

1. **Cron trigger rendering (`<ws:cron>`):**
   - Parse `<ws:cron id="..." name="..." at="...">prompt</ws:cron>` (`wsinbox/cron.go:42-49`, `wsagent/cron_seams.go:111`, preserved verbatim by `wsinbox/user_message.go:85-108`) in `wsdashboard/pageview_inbox_parse.go` / `pageview_inbox.go` (using non-persisted view helpers if needed) and render a borderless tonal cron trigger row in `dashboard.tmpl` (reusing `js.cron.*` and adding localized labels across all 11 catalogs) showing schedule identity/timestamp and collapsible or clean prompt content instead of raw XML in a user bubble. Malformed `<ws:cron>` input falls back safely to plain text.

2. **Alarm verification steer rendering (`<ws:alarm-check>`):**
   - Parse `<ws:alarm-check>...</ws:alarm-check>` (`wsalarm/watcher.go:337-345`, recorded as `KindUser` via `DeliverAlarmCheck` `wsagent/alarms.go:84-103` -> `takeSteer` -> `userEvents` `wsagent/children.go:742-749`) into a borderless tonal alarm-check system row with localized summary header and clean/collapsible details instead of raw XML/JSON in a user bubble, preserving `turnAlarmCheckOnly` lifecycle behavior (`wsagent/alarms_lifecycle_test.go:70-78`) and falling back safely to plain text when malformed.

3. **Three `SystemNotice` raw-leak fixes (`quota_continuation`, `answer_check`, `capability_grant`):**
   - Derive display-only categories from existing `RingUser.Text` using strict complete producer-format matching; add no persisted subtype fields on `Event`, `RingEntry` or `Entry`, and do not overload host-failure `Notice` (10879).
   - Preserve runtime `Entry.SystemNotice` classification under (10880); quota/answer-check keep their existing boolean values, capability grants keep their existing behavior, and unrelated notices such as approval prompts remain unaffected. Exact producer anchors:
     - Quota auto-resume: both fixed retry prompts (`wsagent/quota_continuation.go:71-75,480`).
     - Answer-check nudge: exact format and item-ID constraints (`wsdashboard/ack_check.go:73,77,384`).
     - Capability grant notice: exact format (`wsagent/capability_grant.go:549,565`, `runner_operations.go:329-333`; existing `SystemNotice: true` remains unchanged).
   - Render all three in `dashboard.tmpl` as borderless tonal system-notice rows clearly distinct from `.msg.user .bub`, localized across all 11 `wsi18n` catalogs.
   - Use the same strict display-only matchers for newly delivered and historical `RingUser` entries matching the exact producer formats (`quota_continuation.go:71-75`, `ack_check.go:73,77` reusing `IsAnswerCheckNudge` constraints, `capability_grant.go:549`) so conversation history renders cleanly; casual mentions/near-matches stay ordinary text, exact user copies receive display-only treatment per (10879), and unmatched/truncated text remains visible per (10883).

4. **`[ws call_user]` wake exec-detail polish:**
   - Update `wsdashboard/user_alert_command.go:123-144,167-176` / `wsdashboard/conversation_presentation.go` / `dashboard.tmpl` so `[ws call_user]` command-completion wakes preserve structured exec details (command/exit/output card or disclosure), leveraging trusted wake metadata. Cover both inline `composerAlertWake`/`composerReceipt` payloads (`composer_exec_run.go:379-422`: `[user ran from the dashboard]`, command, inline/file output, no `exec.tail` trailer) and background-converted `AlertExecNotice` payloads (`user_alert_command.go:167-176`: wrapped `[ws exec]` notice with its trailer). Removing the common wrapper alone is insufficient (10881); reuse existing `KindWake` and trusted `exec:...` EventID classification and add zero persisted alert/provenance fields under (10879).

5. **11-catalog i18n parity & non-goals:**
   - Add all new Phase 2 display strings across all 11 `wsi18n/tables/*.json` catalogs (`keys_test.go:381-385`).
   - Keep all already-handled capsule/wake/mail types and model-only injections (`<ws-restore>`, `<ws-ambient>`, `<ws-advisory>`, `<ws-router>`) unchanged.

#### Verification (Phase 2)

- **Go unit & integration tests:**
  - `agents-plugin-tool/internal/wslive` (existing T0 field-set/divergent-union checks pass unchanged; persisted text/fields and `RingEntry.Notice` untouched).
  - `agents-plugin-tool/internal/wsinbox`: `cron_test.go`, `inbox_test.go`, `user_message_test.go`.
  - `agents-plugin-tool/internal/wsagent`: `cron_seams_test.go`, `alarms_lifecycle_test.go`, `quota_continuation_test.go`, `capability_grant_notice_test.go`, `exec_notice_test.go`.
  - `agents-plugin-tool/internal/wsdashboard`: `pageview_inbox_test.go`, `pageview_conversation_test.go`, `inbox_live_render_test.go`, `cron_routes_test.go`, `user_alarms_test.go`, `ack_check_test.go`, `quota_continuation_test.go`, `user_alert_test.go`, plus unchanged runtime `SystemNotice` behavior for quota/answer-check/capability and untyped notices, mixed-message per-block classification, inline/file-output and background-converted `call_user` detail rendering, unmatched/truncated-body preservation, spoof/ordinary-prose negative tests and malformed `<ws:cron>` / `<ws:alarm-check>` plain-text fallback tests.
  - `agents-plugin-tool/cmd/ws-mcp`: `call_user_exec_test.go`, `dashboard_user_alert_test.go`.
  - `agents-plugin-tool/internal/wsi18n`: `keys_test.go` (11-catalog parity).
- **Browser tests:**
  - `agents-plugin-tool/internal/wsdashboard/quota_continuation_browser_test.go`
  - `agents-plugin-tool/internal/wsdashboard/alert_history_browser_test.go`
  - `agents-plugin-tool/internal/wsdashboard/rail_ack_browser_test.go`
  - Browser assertions verifying `<ws:cron>`, `<ws:alarm-check>`, quota auto-resume, answer-check nudge, capability grant notice (newly delivered and historical text), and `[ws call_user]` wake exec-detail disclosure render as borderless tonal system rows clearly distinct from `.msg.user .bub`.

### Result (c987855622) - 2027-01-01

- Added localized cron, alarm-check, quota, answer-check and capability-grant rows. Trusted `call_user` command completions use the existing exec disclosure for inline, file and background results. Unknown or mismatched wakes retain the original diagnostics. All 11 catalogs have matching keys.
- Display parsing uses the retained text and existing wake metadata. Exact copies of generated prose can look like system rows but confer no authority. No producer bytes, runtime `SystemNotice`, host-failure `Notice`, persistence or compatibility-ledger entries changed.
- Independent review found two boundary errors. Quoted cron and exec messages now stay inside length-framed attachments. A malformed legacy prefix stops at the next decoded user message, preserving its timestamp, bubble and Copy text. The alert fixtures now create fresh objects to avoid copying a mutex. Fresh reviewers checked the final repairs.
- At `c987855622`, all 281 selected Go tests passed, including 106 dashboard tests under race detection. Dashboard and locale vet checks produced no diagnostics. All 42 locale tests, frontend verification, asset and daemon builds, frontend and CSS contracts, harness guard, Windows static checks and both wait ratchets passed. The six optional browser cases skipped by the default Node run passed separately in a serial 40-test run. Zero warnings and no new ratchet rows.
- All 14 headless browser tests passed at `4e64d229ba`. Only `delivered_alert_test.go` changed afterward. The delivered-message browser test passed again on the final fixture across all eight combinations of delivery mode, language and theme.
- The local build was verified without reloading the live daemon. Home Main owns the authorized reload after merge.
