---
title: "대화창 메일 웨이크 묶음·원격 관계·앰비언트 매칭 누락 수정"
related: [261214-refactor-retire-turn-done-report-contract-and-unify-mail]
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 3004b3282fcd0417
sage-review-completeness-reviewed: 3004b3282fcd0417
completed: 2026-12-16
---

# Fix Dashboard Mail-Wake Batch, Ambient, and Relation Matching

## Background

The dashboard conversation projection can leave a mailbox wake as a raw
duplicate row instead of presenting it on the retained peer-mail card. The
failure surface includes multi-message mailbox batches, relation headers from
remote delivery, and steered messages whose submitted text ends with a
`<ws-ambient>...</ws-ambient>` trailer. The related
`261214-refactor-retire-turn-done-report-contract-and-unify-mail` ticket is
retiring the older child-report path and carries the 30-second child-mail
debounce; this ticket owns the dashboard-side wake-to-mail presentation match
that must work ahead of or alongside that debounce.

The current projection builds `ConvEntry` values in
`internal/wsdashboard/pageview_conversation.go:81-147`, then calls
`linkMailWakes` before `collapseBoardNudges`. The existing implementation is
single-message-specific at `internal/wsdashboard/conversation_mail_wake.go:16`
and currently recognizes only three relation lines at `:20`. The verified
source graph is cycle-free for a shared lower-level definition in
`internal/wsmailbox`: `mcp` imports `wscompact`, `wsdashboard`, and
`wsmailbox`; `wsdashboard` imports `wscompact` and `wsmailbox`; `wscompact`
does not import any of those three packages; and `wsmailbox` imports none of
them. `internal/wscompact/dialog.go:670-672` also records why `wscompact`
must not import `mcp`, which consumes `wscompact`. Decision `(4466)` selects
`internal/wsmailbox` as the shared package.

## Decisions

- **(4459)=a — repair dashboard mail-wake matching in a dedicated bug ticket.**
  Fix `internal/wsdashboard/conversation_mail_wake.go` (`linkMailWakes` and
  its interaction with `collapseBoardNudges`) so multi-message batches, all
  remote relation headers, and steered `<ws-ambient>` trailers pair reliably
  onto peer-mail cards instead of leaking raw duplicate wake rows. This work
  is required ahead of or alongside
  `261214-refactor-retire-turn-done-report-contract-and-unify-mail`'s 30-second
  debounce.

- **(4465)=a — recognize and pair the full claimed batch.** Extend
  `mailBatchHead` (`conversation_mail_wake.go:16`) from literal
  `1 message(s)` to `[1-9][0-9]* message(s)` and pair multi-message batch
  members, including legend-first and headless continuation envelopes matching
  `wscompact.pairMailWakes` at `internal/wscompact/dialog.go:582-659` and
  `formatMailBatch` at `internal/mcp/lead_mail.go:632-646`. Ensure
  `collapseBoardNudges` (`conversation_mail_wake.go:125-164`) preserves
  `MatchedMailWake()` entries in mixed batches.

  As confirmed in (4473), this supersedes the single-message restriction
  in `d1109b20a7` and `45c86bc77f`. Each envelope produces its own wake,
  with the recipient head only on the first. Retain headed recipient
  validation, unique complete-body claims and counted nudge boundaries
  under (4468), (4470) and (4471).

  **Rejected:** Keeping the literal `1 message(s)` header, which discards
  later batch members or hides an already matched mail wake.

- **(4466)=a — use one shared relation-header definition in
  `internal/wsmailbox`.** Consolidate the six `[relation: ...]` headers
  (`parent`, `child`, `peer`, `remote`, `remote-owner`, `remote-room`) in this
  verified cycle-free lower-level package, and add a parity guard test covering
  `mcp`, `wscompact`, and `wsdashboard`.

  **Rejected:** Keeping three divergent slices in `mcp/lead_mail.go:581`,
  `wscompact/dialog.go:661-668`, and
  `wsdashboard/conversation_mail_wake.go:20`, which allows delivery-header
  handling to drift.

- **(4467)=a — strip only the trailing ambient block before comparison.** Match
  `wscompact/projection.go:345-353` `stripMailAmbient` when comparing a wake to
  retained mail. Steered wakes may contain ambient trailers as shown by
  `wsagent/runner_conv_input.go:235,262,296` and
  `wsagent/ambient.go:115-178`; preserve raw wake `Text` and never mutate
  stored ring entries (`conversation_mail_wake_test.go:197-200`).

  **Rejected:** Unstripped exact body comparison, which fails to pair steered
  wakes solely because of injected context and risks exposing duplicate rows.

- **(4468)=a — retain strict unique-claim matching.** Preserve the
  `count==1` / `uses==1` ambiguity guard with no timestamp/proximity guessing
  (`conversation_mail_wake.go:54-58,95-109`), pin `RFC3339Nano` timestamp
  parsing, and add regression coverage for `confirmSteer` non-contiguous wake
  ordering. This prevents mis-pairing repeated `"(no final message)"` turns or
  requeued `Return` duplicate history entries (`lead_mail.go:491-492`).

  **Rejected:** Heuristic timestamp/proximity matching, which can associate
  repeated bodies or requeued history with the wrong wake.

- **(4469)=a — compatibility tier T0 (transparent), patch-safe for v0.55.9.**
  `linkMailWakes` and `collapseBoardNudges` transform only the in-memory
  `[]ConvEntry` projection (`pageview_conversation.go:81-147`); stored ring
  records are never mutated (`conversation_mail_wake_test.go:197-200`); and
  there are zero MCP tool/wire, persisted-store, or manifest schema changes
  (T0 criteria in `ai-docs/manuals/release-compatibility.md:53-62`).
  Old and new builds consume the same ring and envelope formats. Reopening
  with the new build recomputes the view from the unchanged records.

  **Rejected:** Introducing a wire, persisted-store, manifest, or minor-bump
  compatibility boundary for this projection-only fix.

- **(4470) Validate the recipient when a batch head is present.** Require
  nonempty `self` throughout. A headed wake must still resolve to `self`
  (raw key or scrubbed reply ID). Reject malformed or foreign heads. For a
  generated standalone legend followed by an envelope or a bare envelope,
  apply the same unique received-peer/body claim within this session's view
  even if the head is off-page or unrelated entries intervene. Requiring a
  preceding visible head would lose continuations under (4465) and (4468):
  `internal/mcp/lead_mail.go:632-646` emits it once, and
  `internal/wscompact/dialog.go:586-606` parses each wake independently.

- **(4471) Count matched peer wakes as run boundaries within a nudge batch.**
  A matched wake retains its original head if present, consumes one position
  in the batch count and ends the current nudge run. Keep the card visible.
  Allow subsequent adjacent nudges to form a new run within the remaining
  count and source. Preserve the existing no-head fallback for nudge grouping.
  Commit `45c86bc77f` and `internal/wsdashboard/conversation_board_nudge_test.go:194-257`
  require peer boundaries even when a legend precedes the peer. Merging
  across the card or dropping the remaining count violates that contract.

- **(4472)=a — preserve counted whiteboard nudge summaries first.**
  `internal/mcp/whiteboard_nudges.go:387` posts as system. The claim records
  that sender and body (`mailbox_tools.go:474-478,849-858`), and
  `dashboard_mailbox_memo.go:326-329` hydrates the history. Keep recognized
  nudges eligible for `collapseBoardNudges` even when their history is
  hydrated. Apply (4468) and (4470) to each original wake before grouping.
  For a unique match, suppress only the corresponding received `system`
  history row with its keyed marker. Leave ambiguous history visible.
  Retain all raw nudge texts and the counted grouping rules in (4471).

  **Rejected:** Option (b), converting each unique system nudge to a
  matched mail card, would split adjacent summaries whenever retained
  bodies are available and change grouping as history expires.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Read and follow `ai-docs/manuals/testing.md` for the unified test-wait
  criteria. New or modified Go tests must use causal waits and the permitted
  `internal/wstestutil` primitives; do not add raw sleeps, arbitrary timers, or
  heuristic timing waits.
- Read and follow `ai-docs/manuals/release-compatibility.md`. Decision
  `(4469)=a` confirms a T0 (transparent), patch-safe compatibility result.
- Keep the behavior in the in-memory `[]ConvEntry` projection. Do not mutate
  stored ring records; the existing regression contract is
  `internal/wsdashboard/conversation_mail_wake_test.go:197-200`.
- Preserve the raw wake `Text`, wake identity, and diagnostics while changing
  only the presentation association and suppression fields needed for the
  matched card or nudge summary.
- Any heavy verification must use host-neutral `ws/exec.locked` after reading
  `ws/config.get(key: "exec.lock_profiles")`; omit a remote profile when none is
  configured. Never hardcode a machine-specific profile name in this ticket or
  its commands.
- Keep the change patch-compatible unless the resolved compatibility decision
  explicitly requires otherwise; no MCP tool, wire, persisted-store, or
  manifest schema change is authorized by `(4459)=a`.

## Prior Art

- `internal/mcp/lead_mail.go:579-621` defines the relation-prefixed envelope
  body and `:632-646` puts the batch header on only the first message.
- `internal/wscompact/dialog.go:582-659` is the existing batch-aware pairing
  reference, including legend-first/headless continuation handling, strict
  unique claims, `RFC3339Nano` parsing, relation trimming, and ambient
  stripping. Its relation list is at `:661-668`.
- `internal/wscompact/projection.go:345-353` defines `stripMailAmbient`, and
  `internal/wsagent/runner_conv_input.go:217-299` plus
  `internal/wsagent/ambient.go:115-178` show how steered text receives the
  ambient trailer. `internal/wsagent/runner_mail_debounce.go:15` is the current
  debounce declaration in this checkout.
- The verified Go package query was
  `go list -f '{{.ImportPath}}\\n{{join .Imports "\\n"}}' ./internal/wsmailbox ./internal/mcp ./internal/wscompact ./internal/wsdashboard`
  from `agents-plugin-tool`. It showed `internal/wscompact` cannot import
  `mcp` without creating the existing higher-level dependency cycle, while
  `internal/wsmailbox` is the cycle-free lower-level package selected by
  `(4466)` for the shared relation definition.

## Prior Decisions

- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (2026-12-14, Decisions): "Raise subagentMailDebounce (runner_mail_debounce.go:15) from 5s to 30s so a worker's mailbox.send waits for its own !holding TurnDone (preventing double-wakes even when closing text/cleanup exceeds 5s)" — bearing: constrains
- 261203-feat-compaction-restore-mail-1kib-cap (2026-12-03, Decisions): "leaving ambiguous matches unpaired rather than stealing an ID. Carry the ID into derived restore text without a new persisted field." — bearing: supports
- 0ff2f42aea (2026-11-30, commit): "MailBytes() keeps max(e.BodyBytes, len(e.Body), len(e.Text)) for matched wakes so byte/token badges are unchanged." — bearing: constrains
- e5519aa294 (2026-11-24, commit): "Reused wsdashboard estContextTokens/estContextText/fmtBytes formulas on ConvEntry (MailBytes/MailTokText/MailTokTitle) across standalone mail, matched peermailentry, evicted mailline.nobody," — bearing: constrains
- 10b1c65f9c (2026-11-22, commit): "Dashboard: besides headLine() for mailBatchHead/nudgeBatchSize, collapseBoardNudges' [-prefix reset and boardNudgeMail ignore a standalone legend paragraph." — bearing: constrains
- 103df0599a (2026-11-19, commit): "Copied relationLines and trimRelationLine into internal/wsdashboard/conversation_mail_wake.go because internal/mcp already imports internal/wsdashboard, so direct reuse would introduce an import cycle." — bearing: superseded by (4466) for the copied list. The import cycle constraint remains.
- 45c86bc77f (2026-11-15, commit): "Bound collapsing by the header count and adjacent mail wakes, breaking runs on peers or malformed members. Without a header, show recognized nudges individually rather than guessing batch membership." — bearing: constrains grouping. Its single-message pairing limit is superseded by (4465).
- d1109b20a7 (2026-11-15, commit): "Reject ambiguous/repeated, truncated and multi-message batches." — bearing: partially superseded by (4465) and (4470) for batches and headless continuations. Explicit recipients must match and ambiguity and truncation still preclude pairing.
- d98dc22172 (2026-11-15, commit): "Choose a presentation-only suppression marker rather than deleting a slice entry: a hidden data-entry element preserves ring indexes, the browser's oldest-entry history cursor, gap detection" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsmailbox (new shared relation definition), internal/mcp/lead_mail.go, internal/wscompact/dialog.go, internal/wsdashboard/conversation_mail_wake.go, and tests |
| scope.surface | cross-module | shared relation-header definition in internal/wsmailbox consumed across internal/mcp, internal/wscompact, and internal/wsdashboard |
| scope.new_public_symbol | yes | shared relation-header logic in internal/wsmailbox must be accessible to mcp, wscompact, and wsdashboard |
| scope.new_type_contract | no | none (ConvEntry, ring entries, and mailbox/wire schemas stay unchanged) |
| scope.test_surface | existing | internal/wsdashboard/conversation_mail_wake_test.go, internal/wsdashboard/conversation_board_nudge_test.go, internal/wscompact/mail_restore_cap_test.go, internal/mcp/lead_mail_test.go, plus new parity guard test |
| complexity.reuse_points | confirmed | wscompact.pairMailWakes (internal/wscompact/dialog.go:582-659), stripMailAmbient (internal/wscompact/projection.go:345-353), trimMailLegend (conversation_mail_wake.go:43-52), formatMailBatch (lead_mail.go:632-646) |
| complexity.side_effect_risk | moderate | changes shared relation trimming across mcp, wscompact, and wsdashboard plus linkMailWakes and collapseBoardNudges in-memory projection |
| risk.correctness | moderate | multi-message continuation envelopes, confirmSteer non-contiguous wake ordering, mixed nudge+mail batch preservation, and count==1/uses==1 ambiguity guard |
| risk.fit | moderate | consolidating relationLines into cycle-free internal/wsmailbox while keeping ConvEntry projection and entry-cache invariants intact |
| risk.test | moderate | existing TestConversationMailWakeAssociationFallbacks multiple-messages case (conversation_mail_wake_test.go:78-81) expects false and must be updated alongside new batch, relation, ambient, RFC3339Nano, and confirmSteer coverage |
| risk.security_or_contract | low | T0 in-memory []ConvEntry projection only (pageview_conversation.go:81-147), zero wire/store/manifest changes, ring non-mutation contract at conversation_mail_wake_test.go:197-200 |

## Phases

### Phase 1: Repair batched, related, and steered wake presentation

Implement the confirmed `(4459)=a` dashboard projection behavior and the
settled `(4465)`–`(4473)` contracts. Render an unambiguous peer match once
on its mail card. Keep recognized system nudges in the nudge presentation
under (4472). Preserve unmatched mail and wake diagnostics. Add focused regression coverage
for the batch, relation, ambient, timestamp/order, ambiguity, and
ring-preservation contracts. Verify the affected Go package and focused tests
using the unified wait criteria, then run the ticket's T0 compatibility checks.

Retire the single-message-only matcher and correct both stale comments about
single-message pairing and nudges lacking retained history. Replace
the three local relation lists in (4466) with the shared definition, preserving
MCP envelope output and compact restore behavior. Leave delivery, debounce,
history storage and frontend markup unchanged.

**Verification**

- Update the obsolete negative expectations in
  `TestConversationMailWakeAssociationFallbacks` ("multiple messages") and
  `TestConversationBoardNudgeBatchPeerFirstKeepsStoredMail`. Cover a matched
  first peer followed by a collapsed pair and a matched middle peer splitting
  two runs. Check one visible card per peer match, keyed suppression markers,
  original wake text, byte counts and unchanged serialized ring records.
- Mix two distinct adjacent `system` nudges with hydrated received history
  and a matched peer. Assert one counted summary containing both raw texts,
  one visible peer card and keyed markers for each suppressed history row.
  Duplicate one system history entry and check both ambiguous rows remain
  visible. Remove hydration for the nudges and verify grouping stays stable
  while history suppression clears.
- Exercise (4470) with both header namespaces, partial pages, standalone
  legends and interleaved steer confirmations. Retain negative coverage for
  malformed timestamps, wrong recipients, truncated wakes, missing bodies,
  sent mail and duplicate claims in either direction. Keep embedded
  envelope-like body text intact. Check a fractional RFC3339Nano stamp and
  both trailing and interior ambient blocks.
- Start with focused untagged `MailWake|BoardNudge` Go tests and rendered HTML
  assertions. Use a live visual check for the visible grouping change under
  `ai-docs/manuals/testing.md` (3807). Omit broad browser sweeps.
  From `agents-plugin-tool` under the host-neutral lock above, run
  `go test -count=1 ./internal/wsdashboard ./internal/wscompact ./internal/wsmailbox ./internal/mcp -timeout 40m`
  including the six-relation parity guard, and
  `go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`.
  Review the implementation diff against (4469) for unchanged envelope,
  wire, store and manifest formats.

### Result (5851fb3770) - 2026-12-16

The dashboard indexes received mail by sender and complete hydrated body,
then counts claims across the page before replacing any wake. Only a unique
match in both directions produces a card. The card keeps the wake key,
position, diagnostics and byte accounting, and retains the mail timestamp
in `data-at`. A matched peer consumes one batch position and separates
adjacent nudge runs. Unique system history becomes a hidden keyed marker
while the original wakes still supply the counted summary.

The shared mailbox helpers remove one known relation line and the trailing
ambient block for comparison. The MCP manual now covers remote delivery too.
T0 is unchanged. Both versions format the same envelopes and write the same
ring fields (`internal/mcp/lead_mail.go:587-631`,
`internal/mcp/live_snapshot.go:1355-1373`). Reopening rebuilds the projection
from unchanged records (`internal/wsdashboard/pageview_conversation.go:81-147`,
`internal/wsdashboard/conversation_mail_wake.go:88-196`). No delivery, debounce,
wire, store, manifest or frontend markup changes.

Verification on Go 1.23.0

- Focused dashboard `MailWake|BoardNudge`, compact `RestoredMailPairing|Relation`
  and MCP `MailRelation|FormatMailBatch` passed, including relation parity,
  rendered markers, hydration changes on a reused cache and ring preservation.
- Both `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` passed.
- An isolated Chromium dashboard showed two two-message nudge summaries
  separated by one peer card. Seven hidden markers preserved all ten keys.
  The temporary Go overlay needed `-vet=off` because Go 1.23 vet opened the
  virtual test path on disk. Regular package checks retained default vet.
  No live daemon swap or broad browser sweep.
- The four-package command passed `mcp`, `wscompact` and `wsmailbox`.
  Only `TestInsightsWatermarkRestartEmptyModifiedAndNoop` failed in
  `wsdashboard` on its process-wide file counter. A dashboard rerun with
  Python 3.15 passed that test but `TestDaemonBridgeExcludesLANStreamsAndEnforcesWSFrameCap`
  received a holder greeting on the HTTP socket. Both passed five consecutive
  focused runs. The final full dashboard rerun passed in 814.975s without
  source changes. The three broad runs reported 44, 9 and 9 skips respectively
  for platform, environment and opt-in cases, with zero warnings.
- Independent `code-review-lite` and `code-review-performance:medium` found
  no issues in `4fc07ad4e8..de1e4241a4`. The manual's six literal headers
  match the shared helper and `git diff --check` passed.
