---
title: "유저 메시지 라우터 판단 근거(reason) 출력 및 관측성 도입"
blocked-by:
  - 261227-bug-erouter-sidecar-idle-and-board-alignment
related:
  261227-bug-erouter-sidecar-idle-and-board-alignment: prerequisite alignment of router classifier and board admission on 0.57.1 develop
  261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff: governing pre-router contract and card model
  261216-feat-user-message-ephemeral-pre-router: base user-message pre-router
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d7a1f88dd39bc2c6
sage-review-completeness-reviewed: d7a1f88dd39bc2c6
promoted: 2026-12-27
completed: 2026-12-28
---

# User-Message Router Decision Reason Output and Observability

## Background

During whiteboard dogfooding on 2026-12-27, the Owner asked why the user-message pre-router (`sidecar-pre` / `erouter`) makes each routing decision and requested adding `"reason"` to the router output.

A read-only audit of `agents-plugin-tool/internal/wsagent/` and `agents-plugin-tool/internal/wsdashboard/` established that no classifier rationale exists today:

- `routerInstructions` (`wsagent/router_classifier.go:16-20`) asks the fast `decision`-tier model to return only 4 keys (`route`, `confidence`, `mixed`, `lead_delivery`). The local JSON schema (`routerTargets.schema`, `:147-164`) is not sent to the model (`ephemeral_pool_exec.go:38-39,266-270`, `ephemeral_pool_turn.go:122-123`); the final sentence lists the required fields. `tinyAcquire` uses `ResolveDecisionIn` and the call is attributed to `user-message-router` / `tiny` (`router.go#L91-L96`, `tiny.go#L18-L33`, `router_classifier.go#L98-L109`). The router's `validateReply` replaces generic schema validation. The router also parses the returned reply independently for pools that omit the hook (`router_classifier.go#L127-L132`).
- The strict hand-written parser (`routerTargets.verdict`, `wsagent/router_classifier.go:178-237`) enforces a closed 4-key allowlist (`routerReplyKeys`) and a 2048-byte raw reply cap; any extra key such as `"reason"` rejects the entire reply (`classifier_invalid_reply` in the Skip Ring) and leaves the message on the normal Lead path. The pool logs validator rejection as `rejected_summary` (`ephemeral_pool_exec.go#L263-L285`). Both `confidence` and `mixed` are consumed for Lead fallback overrides (`:225`) and then discarded.
- Routed Explore/Board cards (`RouterCard`, `wsdashboard/router.go:33-49`; tooltip in `frontend/src/router-stack.ts:344`) use `agent + " · " + route` for the route badge tooltip, while Lead verdicts (`leadRoute`, `wsagent/router_delivery.go:16-28`) produce no card at all. The RAM Ephemeral Call Log stores redacted, capped output for completed pool calls with replies, including rejected replies. It has no parsed verdict. A pre-Execute bypass has no call record (`router_classifier.go#L67-L81`, `ephemeral_pool_exec.go#L275-L292`, `ephemeral_log.go#L297-L316`).

## Decisions

- **(9854)=a (confirmed 2026-12-27):** Surface routing rationale (`reason`) together with forced Lead-override reasons (`mixed` intent or non-high `confidence`) in Ephemeral Audit (covering all classifications: Lead, Explore, and Board) and on Routed Cards (Explore / Board tooltip and auxiliary display), without adding cards or banner noise to ordinary Lead messages.
  - *Rejected:* Adding a new live UI indicator or drawer on ordinary Lead messages (`(9854)=b`); restricting rationale visibility solely to Ephemeral Audit / debug logs with no routed card display (`(9854)=c`).
- **(9855)=a (confirmed 2026-12-27):** Require `reason` in the classifier prompt and schema, while parsing it gracefully so an omitted or empty `reason` never invalidates the routing verdict (preventing silent regressions of Explore/Board routing or `steer`/abort delivery into plain `lead` `follow_up`), and truncate overlong `reason` values cleanly.
  - *Rejected:* Strictly rejecting the entire classification reply (`classifier_invalid_reply` -> `lead` `follow_up` fallback) whenever `reason` is missing or malformed (`(9855)=b`).
- **(9856)=a (confirmed 2026-12-27):** Instruct the classifier to write `reason` as one brief sentence (at most 120 characters) in the same language as the user's query (Korean for Korean queries; multilingual downstream-compatible).
  - *Rejected:* Always outputting `reason` in fixed English (`(9856)=b`).
- **(9857)=ok (confirmed 2026-12-27):** Placement, sequencing, and compatibility tier — standalone `0.57.1` `develop`-only **T0 transparent** `feat` ticket `261227-feat-erouter-decision-reason-and-observability` (`blocked-by: [261227-bug-erouter-sidecar-idle-and-board-alignment]`, committed on `ticket/261227-erouter-decision-reason`, `release/0.57.0` untouched) to keep `release/0.57.0` frozen and avoid merge conflicts on adjacent edits in `router_classifier.go` and `router_board.go`.
  - *Rejected:* Bundling into the in-flight sidecar alignment ticket or targeting `0.57.0`.
- **(9858)=ok (confirmed 2026-12-27):** Raw reply cap, scrubbing, and memory/contract boundaries — raise the raw classifier reply cap from `2048` B to `4096` B (accommodating Korean UTF-8 ~3 B/char reasons), scrub via `wscompact.Scrub` and rune-truncate `route_reason` to <=120 runes before storing on `RouterCard` (including the new fields in `reserveRouter` / `settleRouter` byte budgeting inside the 1 MiB RAM history cap), and keep free-text `reason` strictly out of the 64-entry Skip Ring (`router_pre_execute`, `wsdashboard/ephemeral_calls.go:104-105`) and Lead `<ws-router>` passive context (`wsagent/passive_router.go:48-87`).
  - *Rejected:* Keeping the `2048` B raw cap or emitting free-text rationale into the Skip Ring / `<ws-router>` passive context.
- **(9859)=ok (confirmed 2026-12-27):** Override metadata, Ephemeral Audit summary, and routed card display — preserve `confidence`, `mixed`, and an explicit override indicator (`override_reason` when `mixed=true` or non-high `confidence` forces a `lead` fallback) alongside `route_reason` on parsed verdicts; display a parsed summary in Ephemeral Audit (`frontend/src/ephemeral-audit.ts`) and a compact 1-line truncated caption plus full hover tooltip on routed Explore/Board cards (`frontend/src/router-stack.ts`, rendered via `textContent`, 11-locale `wsi18n` labels, tolerating omitted fields from older daemons).
  - *Rejected:* Tooltip-only card display or raw-JSON-only Ephemeral Audit without parsed override/rationale summary.
- (9855) and (9858) supersede only the four-property limit and 2048-byte cap of (7399) in `261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff`. Its four routing fields and the commit-time steer checks remain required.
- **(9866) [announced, auto-confirmed] Invalid rationale values.** Under (9855), ignore a single non-string `reason` (including null, object or array) in an otherwise valid reply. Keep strict rejection for malformed JSON, duplicate or unknown keys, invalid routing fields, trailing content and replies over the new cap (`router_classifier.go#L178-L224`).
- **(9867) [technical, auto-confirmed] Override attribution.** Report the effective classifier route and mark the `mixed || confidence != "high"` branch even for a requested Lead route, where it suppresses steer. Preserve both causes when they coincide. The raw Output still shows the model request.
  - *Rejected:* Comparing route names alone. That misses a forced Lead follow-up on a requested Lead steer (`router_classifier.go#L222-L234`). Later delivery checks in `router_delivery.go#L39-L49` are separate.
- **(9868) [technical, auto-confirmed] Audit source.** Carry the accepted, sanitized verdict as optional per-call detail from synchronous raw validation through the terminal log write to the existing Output tab. Keep the original redacted output and its copy action. The classification summary describes the verdict before admission.
  - *Rejected:* Recomputing the override from the displayed output in TypeScript. The log redacts and caps that text before the client sees it, and a rejected reply can also have output (`ephemeral_log.go#L297-L316`, `ephemeral_pool_exec.go#L263-L292`).
- **(9869) [announced, auto-confirmed] Override visibility.** Under (9854) and (9859), routed cards show the classifier rationale. Both override causes select Lead before admission (`router_classifier.go#L133-L144`, `router_classifier.go#L222-L229`). Only Ephemeral Audit can show those causes because Lead has no card.
- **(9870) [technical, auto-confirmed] Override encoding.** Use an optional `override_reason` array of fixed codes in the parsed audit verdict. Include `mixed` for mixed intent and `non_high_confidence` for medium or low confidence, in that order when both apply. Omit it when neither applies. Give each code its own localized label.
  - *Rejected:* A single winning code loses a cause when both apply (9867).
- **(9871) [technical, auto-confirmed] Missing rationale in Audit.** Show a localized neutral “No reason provided” label when a parsed verdict lacks a usable rationale. When the entire verdict is absent, preserve the existing Output view.
  - *Rejected:* Leaving an empty space for both cases. It would hide the distinction between an ignored rationale and a daemon without verdict metadata.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- **Landing order.** Apply the classifier changes on top of the confirmation and busy-board changes (pending 261227-bug-erouter-sidecar-idle-and-board-alignment). This checkout still has the old prompt and board bypass (`router_classifier.go#L16-L20`, `router_classifier.go#L67-L81`).

- **Target branch & compatibility (`(9857)=ok`):** `0.57.1` (`develop` only; zero edits to `release/0.57.0`). **T0 transparent** (`ai-docs/manuals/release-compatibility.md`): RAM-only cards and Ephemeral Call Log, additive `omitempty` card rationale ignored by older `validSnapshot` pages (`router-stack.ts#L98-L117`), optional call detail ignored by older Output renderers (`lib/ephemeral-audit-popup.ts#L617-L645`), and new UI tolerating absent fields from older daemons.
- **Binding manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md` (bounded RAM card/history byte budgeting and bounded rationale truncation)
  - `ai-docs/manuals/testing.md` (unified waits, no prose-pinning in tests, Windows static guards)
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-neutral multilingual classifier instruction and UI strings)
  - `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md` (routed card and Ephemeral Audit UI changes + 11-locale `wsi18n` tables)
- **No disk persistence & Skip Ring contract (`(9858)=ok`):** Router verdicts and cards stay strictly RAM-only (`TestRouterHistoryLeadIsolationAndDaemonRestart`). Free-text rationale must not enter the 64-entry Skip Ring (`wsdashboard/ephemeral_calls.go:104-105` forbids message content) or Lead `<ws-router>` passive context (`wsagent/passive_router.go:48-87`).
- **Privacy & XSS safety (`(9858)=ok`, `(9859)=ok`):** A model-generated `reason` may quote user, history, or Lead text; scrub via `wscompact.Scrub` and rune-truncate (<=120 runes) before storing on cards, include new card fields in `reserveRouter` / `settleRouter` byte budgeting inside the 1 MiB RAM history cap, and render exclusively via `textContent` (never raw HTML).
- **Synchronous classification latency (unmeasured statically):** Adding a short `reason` adds output tokens on the synchronous pre-send path (`router_http.go` `classifyMessage`); keep the prompt strictly bounded to one brief sentence (<=120 characters) on the fast `decision` tier.
- **Out of scope (`(9854)=a`):** New live UI indicators, cards, or drawers on ordinary Lead messages; logging per-message verdicts to `dashboard.log`.

## Prior Art

- Classifier prompt, local schema, and strict token parser: `agents-plugin-tool/internal/wsagent/router_classifier.go:16-20,147-237`; `ephemeral_pool_exec.go:38-39,266-270`; `ephemeral_pool_turn.go:122-123`.
- Card construction and RAM history budgeting: `agents-plugin-tool/internal/wsdashboard/router.go:33-49`; `wsagent/router_board.go:135-139`; `wsagent/router_roster.go:77`; `wsagent/router_history.go:15-35,139,213-236,345-385`.
- Admission currently passes only the record to `target.admit` (`wsagent/router.go#L185-L203`, `router.go#L232-L239`). Escalation updates the existing Explore card. The temporary copy at `router_escalation.go#L84-L103` supplies a durable handoff (`router_escalation.go#L138`). Snapshot projection reads `e.esc` at `router_history.go#L149-L155`.
- Ephemeral Call Log detail flows through `agents-plugin-tool/internal/wsagent/ephemeral_log.go#L350-L361`, `agents-plugin-tool/cmd/ws-mcp/dashboard.go#L971-L983` and local-only `wsdashboard/ephemeral_calls.go#L126-L133`, `ephemeral_calls.go#L147-L185`. The frontend controller delegates rendering (`agents-plugin-tool/frontend/src/ephemeral-audit.ts#L299-L301`, `frontend/src/lib/ephemeral-audit-popup.ts#L617-L645`). Card rows use `frontend/src/router-stack.ts#L338-L346`, `router-stack.ts#L450-L487`. Existing styles are in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-router.css` and `dashboard-ephemeral.css`.
- Existing strict parser/schema tests and four-key fixtures: `wsagent/router_classifier_test.go#L173-L179` (exact schema), `router_classifier_test.go#L192-L244` (oversize case at L223), `router_delivery_test.go#L37-L39`, `router_diagnostics_test.go#L262`; `wsagent/router_test.go:59-61`; `mcp/router_explore_test.go:196`; `mcp/whiteboard_router_test.go:29`; `frontend/src/router-stack.test.ts`.

## Prior Decisions

- 0e493ce1d9 (2026-12-27, commit): "a server push that only uncovers a card already in the previous snapshot must not auto-expand it." — bearing: constrains
- 15f996e1e6 (2026-12-26, commit): "Audit and ephemeral prepare functions take the lookup as a required argument, so a new production call cannot omit it silently." — bearing: constrains
- 2766dd951a (2026-12-25, commit): "card attachment metadata is capped at 32 entries and 16 KiB and counted in the card's reserve and settle bytes" — bearing: supports
- 261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff (2026-12-24, Decisions): "2048-byte reply cap kept" — bearing: constrains
- 5631d4a153 (2026-12-17, commit): "Cap visible history at 64 cards and 1 MiB of payload" — bearing: constrains
- d610b5b290 (2026-12-17, commit): "Keep the original inbox path authoritative on uncertainty." — bearing: constrains
- 24b51f9f39 (2026-12-17, commit): "The approved UI keeps Q&A outside the transcript." — bearing: supports
- 37a4a0c695 (2026-12-01, commit): "Recorded all EphemeralPool.Execute transitions and per-turn Event.TokenUsages sums (T9) into a pool-owned RAM-only EphemeralCallLog" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/router_classifier.go, router_history.go, ephemeral_log.go, internal/wsdashboard/router.go, cmd/ws-mcp/dashboard.go, frontend/src/router-stack.ts and lib/ephemeral-audit-popup.ts |
| scope.surface | cross-module | wsagent admission and call log, ws-mcp adapter, wsdashboard JSON, frontend and internal/wsi18n/tables |
| scope.new_public_symbol | yes | Additive exported RouterCard and EphemeralCallDetail fields for route_reason and parsed verdict data (9859, 9868). |
| scope.new_type_contract | yes | Five-property classifier schema, tolerant reason parsing and optional T0 snapshot and call detail fields. |
| scope.test_surface | existing | router_classifier_test.go, router_history_test.go, ephemeral_log_test.go, router-stack.test.ts, lib/ephemeral-audit-popup.test.ts and wsi18n/keys_test.go |
| complexity.reuse_points | confirmed | wscompact/checkpoint.go#L104-L113 Scrub, router_classifier.go#L104-L109 validateReply, router_history.go#L213-L236 reserveRouter, lib/ephemeral-audit-popup.ts#L549-L555 renderAuditPopup |
| complexity.side_effect_risk | moderate | Additional synchronous output before delivery and new byte charges on pinned cards and completed calls (router_http.go#L141-L160, ephemeral_log.go#L313-L316). |
| risk.correctness | high | Validation runs before logging and again before dispatch. Rejecting an otherwise valid reply can lose an Explore, Board or steer choice (router_classifier.go#L98-L144). |
| risk.fit | moderate | Prompt and board admission also change in the prerequisite. The call log stores output before the router returns a pageRoute. |
| risk.test | high | Exact four-property and 2048-byte assertions, real pool and stub validators, class-specific overrides, both byte counts, two UI surfaces and eleven locale tables. |
| risk.security_or_contract | high | Untrusted model text can quote credentials. Preserve masking, local-only audit access, plain text, fixed Skip Ring codes and RAM-only T0 data. |

## Phases

### Phase 1: Classifier Reason Capture, Override Preservation, Ephemeral Audit Summary, and Routed Card Display

- **Classifier prompt, schema, and graceful parser (`wsagent/router_classifier.go`):**
  - Update `routerInstructions` (`(9855)=a`, `(9856)=a`) and `routerTargets.schema` to require `"reason"` as one brief sentence (at most 120 characters) in the same language as the user's query.
  - Raise the raw classifier reply cap from `2048` B to `4096` B (`(9858)=ok`), extend `routerReplyKeys` and `routerTargets.verdict` to accept `"reason"`, preserve the routing verdict when `reason` is omitted or empty (`(9855)=a`), scrub via `wscompact.Scrub` and rune-truncate to <=120 runes (`(9858)=ok`), and retain `confidence`, `mixed`, and an explicit forced-override indicator (`override_reason` when `mixed=true` or non-high `confidence` forces a `lead` fallback) on `routerVerdict` (`(9854)=a`, `(9859)=ok`).
  - Apply (9866) and (9867) in both validation paths. Retire the old four-key-only instruction and allowlist, the 2048-byte guard, the obsolete parser comment and the matching size and schema assertions. Keep four-key replies as omission fixtures. Consume a complete JSON value for `reason` and track key presence independently of its value. The current scalar loop rejects null and tests `values[name] != nil` for duplicates (`router_classifier.go#L194-L205`). Mask live values before truncation on both display paths (existing patterns at `wsagent/compaction_evidence.go#L349-L352`, `router_context.go#L99` and `ephemeral_log.go#L514-L528`). Count any ellipsis inside 120 runes. `clipRunes` adds one beyond its argument on truncation (`supervisor.go#L1108-L1114`).
- **Verdict plumbing to Routed Cards and Ephemeral Audit (`wsagent/`, `wsdashboard/`, `frontend/src/`, `wsi18n/`):**
  - Propagate only the sanitized `route_reason` from `routerVerdict` through `pageRoute` and target admission into the Explore and Board cards, retaining it in the owned copy at `router_history.go#L228-L232` and on the same Explore card through escalation. Keep the durable escalation and manual handoff text unchanged (`wsdashboard/router_handoff.go#L137-L174`). Update `reserveRouter` and `settleRouter` byte budgeting inside the 1 MiB RAM cap (`(9858)=ok`), without creating cards or UI banners for ordinary Lead messages (`(9854)=a`) and without placing free-text rationale into the 64-entry Skip Ring (`router_pre_execute`) or `<ws-router>` passive Lead context (`(9858)=ok`).
  - For (9868), pass the sanitized verdict for a successful `user-message-router` call through the per-request validation and finish path (`ephemeral_pool.go#L101-L107`, `ephemeral_pool_exec.go#L263-L292`). Include its retained text in completed body accounting (default 50 calls and 8 MiB, `ephemeral_log.go#L16-L21`). Return a detached optional detail through `ephemeralCallLogAdapter.Get` and `EphemeralCallDetail` only. Keep the list, other roles, rejected calls and pre-Execute skips free of parsed verdicts.
  - Surface a compact parsed summary (effective route, confidence, mixed, localized override causes per (9869)–(9870), and rationale) in Ephemeral Audit (`frontend/src/ephemeral-audit.ts`, `frontend/src/lib/ephemeral-audit-logic.ts` and `frontend/src/lib/ephemeral-audit-popup.ts`, covering Lead, Explore, and Board classifications) and render a compact 1-line truncated caption plus full hover tooltip on routed Explore/Board cards (`frontend/src/router-stack.ts`, `textContent`-only, 11-locale `wsi18n` tables, tolerating omitted fields from older daemons per `(9859)=ok`).
- **Verification expectations:**
  - Go unit/race tests (`wsagent/router_classifier_test.go`, `router_history_test.go`, `router_board_*_test.go`, `router_test.go`, `mcp/router_explore_test.go`, `mcp/whiteboard_router_test.go`) covering: valid `"reason"` in Korean and English, omitted/empty `"reason"` preserving Explore/Board routing and `steer` delivery, Korean UTF-8 replies up to `4096` B and >120-rune truncation without falling back to `lead` `follow_up`, `mixed`/non-high-confidence `override_reason` preservation, `wscompact.Scrub` redaction and `reserveRouter`/`settleRouter` 1 MiB byte budgeting, Skip Ring and `<ws-router>` remaining free of rationale text, and updated schema/fixture tests.
  - Exercise the 4096/4097-byte boundary, ignored nested object and array values with subsequent routing fields, duplicate `"reason":null,"reason":"x"` rejection, invalid envelopes, overlapping override causes, requested Lead steer suppression, admission and escalation retention, and the existing steer recheck (`router_delivery_test.go`, `router_escalation_test.go`). Check the real validation-to-detail path as well as stub pools. Verify live masking, redaction before truncation, body accounting, no cross-call carryover, success vs rejection, local-only access and older payloads (`wsagent/ephemeral_log_test.go`, `cmd/ws-mcp/router_diagnostics_test.go`, `wsdashboard/ephemeral_calls_test.go`).
  - Frontend & i18n tests (`frontend/src/router-stack.test.ts`, `frontend/src/lib/ephemeral-audit-{logic,popup}.test.ts`, and 11-locale `wsi18n` table checks) verifying routed card 1-line caption + hover tooltip, plain-text XSS safety (`textContent`), Ephemeral Audit summary rendering for Lead/Explore/Board verdicts (including each override code and both localized labels together, with no override on routed cards), the (9871) missing-rationale label on a parsed verdict, and graceful rendering without that label when older daemons omit verdict metadata.
  - From `agents-plugin-tool/`, run targeted tests including the new cases. Existing checks include `go test -race -run '^Test(Router|EphemeralCallLog)' ./internal/wsagent`, `go test -run '^Test(RouterExplore|WhiteboardRouter)' ./internal/mcp`, `go test -run '^Test(RouterEphemeral|EphemeralCalls)' ./cmd/ws-mcp ./internal/wsdashboard`, `go test ./internal/wsi18n`, `npm --prefix frontend run verify` and `npm --prefix frontend run build`. With built assets and Playwright, run `go test -tags browser -run '^(TestRouterStackBrowser|TestEphemeralAuditBrowser)$' ./internal/wsdashboard` and check both surfaces, including original Output copy behavior.

### Result (51030afccb) - 2026-12-28

- The classifier requests a brief explanation in the query language. It accepts legacy replies or unusable reasons without losing routing or steer, while rejecting duplicate keys and replies above 4096 bytes. The accepted verdict records the effective route and both applicable Lead override causes before admission.
- Live masking and scrubbing precede the 120-rune limit, including any ellipsis. Only successful router call details expose the parsed verdict. Ephemeral Audit keeps the redacted output and its copy action. Explore and Board cards show a one-line caption and full tooltip. Card and log budgets include the retained bytes. The Skip Ring, passive Lead context, handoff text and ordinary Lead UI stay unchanged.
- Localized the new labels in 11 languages and recorded T0 compatibility with v0.57.0 in row 132. The prerequisite had already landed at f7f7f0a09b. The browser test now checks the trigger inside its right-hand slot to account for the locks readout. Its passing audit case returned to normal CI.
- Local verification passed with 211 targeted race tests across `wsagent`, `wsdashboard`, `mcp`, `cmd/ws-mcp` and `wsi18n`, full wsi18n, all five requested static guards, frontend typecheck and suites (8,554 passes plus six optional cases passed separately), headless `TestRouterStackBrowser` and `TestEphemeralAuditBrowser`, 106 frontend bundles, vet, asset parity, changed-file formatting and diff checks. Two unrelated bundle size notices remain for gallery scenery and remote chat.
- Full review of `a708b0341e85..51030afccb1b` cleared correctness, fit, test coverage and performance in one round. Minor suggestions covered the compatibility evidence list and additional regression tests for the prompt token and Lead session key. Live model latency was not measured.
