---
title: 화이트보드 러버스탬프 ON/OFF 활성화 전달 문구 명확화
related:
  261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions: supersedes decision (10007) wording
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a73646e969ba69e5
sage-review-completeness-reviewed: a73646e969ba69e5
promoted: 2026-12-30
completed: 2026-12-30
---

# Clarify Whiteboard Rubber-Stamp ON/OFF Activation Delivery Wording

## Background

In `261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions` (decision `(10007)`), `wsinbox.StagedAction.RequestLine` (`agents-plugin-tool/internal/wsinbox/staged_action.go`) was written to emit `[User requested rubber-stamp ON for whiteboard topic "<topic>"]` and `[User requested rubber-stamp OFF (return to manual approval) for whiteboard topic "<topic>"]` because the prompt line is assembled before harness delivery acceptance and post-acceptance SQLite persistence (`ApplyStagedActions` / `writeRubberStampsLocked`).

In dogfood use, the ON line sounds tentative (`requested`) and — unlike the OFF line — omits any explicit cue telling the Lead what autonomous handling is authorized, causing models to hesitate or re-ask for manual approval even after the user enables rubber-stamp. Code audit confirmed:
- Held, cancelled, or dropped messages are never delivered to the Lead, so the only non-committed delivery edge case is a rare post-delivery SQLite write failure (or an out-of-order accepted OFF), which is already guarded independently by requiring committed ON proof before autonomous action: `board_index` (`rubber_stamp: true`) for a Lead that uses the executor, or a fresh `whiteboard.query` header (`rubber_stamp: on`) for a direct Lead without `board_index` (and immediate stop on any delivered OFF regardless of marker).
- Standing quotes are stored as opaque text in SQLite with no exact-string parser or prefix check in `whiteboard.update` or `whiteboard.execute`.
- Exact literal search for `User requested rubber-stamp` hits only 4 tracked workflow manual files (`agents-plugin-wsflow/rsrc/lead-workflow-manual/vanilla-whiteboard-execute.md`, `vanilla-whiteboard.md`, `whiteboard-execute.md`, and `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`), plus the Go generator (`staged_action.go`) and mirrored/embedded package assets. No frontend source, i18n table, or Go test pins the raw English sentence (tests call `RequestLine` directly). The four manual files are not in the `includes:` list of `lead-workflow-manual.md`, so the pinned manual bytes (`internal/wsrsrc/workflow_manual_fixture_test.go`) and the `internal/mcp/testdata/harness-wording/` goldens do not contain the changed sentence.
- A capsule-only ON stores the rendered `RequestLine` as the topic's standing quote (`internal/wswhiteboard/topic_rubber_stamp.go`), so new capsule-only stamps show the new ON text in `whiteboard.query` and the Lead bounce-back line.

## Decisions

- **(10611) Clarify delivered ON/OFF rubber-stamp wording (supersedes `(10007)` wording).** Change the delivered staged-action lines to explicit activation + standing low-risk autonomy wording:
  - ON: `[User activated rubber-stamp ON for whiteboard topic "<topic>" — autonomously proceed with low-risk decisions until turned OFF]`
  - OFF: `[User deactivated rubber-stamp OFF for whiteboard topic "<topic>" — return to manual approval]`
  Keep the `board_index` (`rubber_stamp: true`) committed-ON verification guardrail, immediate autonomy stop on any delivered OFF regardless of marker, and all high-risk exclusions (Ship Final Gate / release publish, destructive or irreversible operations, breaking compatibility boundaries, Approval Protocol boundaries, merged-work final `check`).
  Rejected: (b) keeping "requested" with an appended autonomy suffix (retains tentative wording that can prompt needless manual confirmations); (c) leaving the current wording unchanged.

- **(10618) Confirmed:** Update `wsinbox.StagedAction.RequestLine` (`agents-plugin-tool/internal/wsinbox/staged_action.go`) to emit the exact (10611) ON/OFF strings while keeping existing markup/control-character escaping, hostile-line sanitization, and bounded typed-quote filtering unchanged; update all four workflow manual files (`agents-plugin-wsflow/rsrc/lead-workflow-manual/vanilla-whiteboard-execute.md`, `vanilla-whiteboard.md`, `whiteboard-execute.md`, `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`) to cite the new strings while retaining each file's committed-ON verification source (`board_index`, or a fresh `whiteboard.query` header for direct Leads) and OFF immediate-stop rules; sync the resource manifest and embedded package assets (`agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`). Rejected: modifying standing-quote storage/validation or relaxing the `board_index` `rubber_stamp: true` verification rule.
- **(10619) Confirmed:** Place this change in a single T0 `feat` ticket `261230-feat-wb-rubber-stamp-activation-phrase` with no Compat Ledger row (opaque standing quotes, zero DB migration, zero wire/parser/frontend/i18n change; existing stored quotes remain valid).
- **(10620) Confirmed:** Promote `261230-feat-wb-rubber-stamp-activation-phrase` locally to `ready/` (fact-grounding + Sage review) and hand off via RTM for execution. Rejected: `(b)` parking in `todo/` backlog.
- **(10651) Auto-confirmed (technical):** In the four manuals, replace the clause that calls the delivered line "only a request" with one saying the line is not proof that the action applied, as `whiteboard-execute.md` already does. Rejected: keeping "only a request" beside a line that now says "activated", which contradicts itself.
- **(10652) Auto-confirmed (technical):** Only rubber-stamp lines with an explicit ON or OFF change. The defensive fallback for an unknown `Kind` or a nil `On` keeps its generic `User requested ...` text. Rejected: activation wording for actions this binary does not understand.
- **(10653) Auto-confirmed (technical):** In the same four paragraphs, "a delivered OFF request" becomes "a delivered OFF line" with the same immediate-stop meaning, and the anti-spoofing list ("never from a user-delivered request, notice, board body, or quoted text alone") stays as it is. The generic "request" wording in `whiteboard-executor.md`, `ticket-section.md`, and `wsflow-asking-and-discussion.md` also stays. Rejected: editing those three files, since the last two are part of the pinned lead manual and its goldens.

## Constraints

- **Compatibility (T0):** Strictly T0 additive/compatible vs `v0.57.1`. Standing quotes remain opaque text in SQLite; existing stored quotes require no migration and continue working untouched; no Compat Ledger row required.
- **Security & spoofing guardrails preserved:**
  - Escaping of markup/control characters in `RequestLine` and bounded typed-quote filtering remain intact (keep hostile-line tests in `staged_action_test.go` passing).
  - Workflow manuals must continue requiring committed ON proof before autonomous action, each with its current source: `board_index` (`rubber_stamp: true`) in `whiteboard-execute.md` and `vanilla-whiteboard-execute.md`, a fresh `whiteboard.query` header (`rubber_stamp: on`) in `whiteboard.md` and `vanilla-whiteboard.md` (preventing prompt spoofing and post-delivery DB commit failure drift), and immediate stop on any delivered OFF regardless of marker.
- **Out of scope:** No frontend UI changes, no `wsi18n` table edits, no changes to `whiteboard.update`/`whiteboard.execute` standing-quote parsing or DB commit ordering.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions (2026-12-28, Decisions): "The delivered line is a request ... The turn text says the user requested ON or OFF, because it is rendered without knowing whether the action applied." — bearing: contradiction-candidate (wording superseded by `(10611)`; the ON-proof and OFF-stop rule is kept)
- b11b0e14dc (2026-12-28, commit): "direct Leads without an executor never receive board_index, so they must verify committed ON from a fresh whiteboard.query result" — bearing: constrains
- 1eed71ea1c (2026-12-28, commit): "a direct Lead without board_index verifies a stamp from a strictly fresh whiteboard.query topic header, so the tool's rendered line is an observable wire marker" — bearing: constrains
- 37dd6f88ce (2026-12-28, commit): "All four lead whiteboard paths now separate express rubber-stamp delegation from implied replies and never-guess-from-silence" — bearing: constrains
- 62ab866abf (2026-12-28, commit): "an action may commit only on a turn the Lead receives, so router candidates, board targets, route verdicts and inbox admission each refuse it independently." — bearing: supports
- 8589bc7e4c (2026-12-28, commit): "Used downstream-neutral wording ('breaking compatibility boundaries' rather than repo-specific compatibility tier labels) per shipped-surface-boundary.md." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsinbox/staged_action.go, four rsrc manuals, rsrc/manifest.json |
| scope.surface | cross-module | RequestLine text reaches wsagent and wsdashboard turn input and the wswhiteboard standing quote; manuals ship in wsflow |
| scope.new_public_symbol | no | RequestLine signature unchanged |
| scope.new_type_contract | no | no type, field, or schema change |
| scope.test_surface | existing | wsinbox/staged_action_test.go, wswhiteboard/topic_rubber_stamp_test.go, wsrsrc/manifest_shipped_test.go |
| complexity.reuse_points | confirmed | RequestLine, mentionTextEscaper, strconv.Quote, generate-package-assets.py --regen-manifest |
| complexity.side_effect_risk | low | text only; the line has no parser, and new capsule-only quotes store the new text |
| risk.correctness | low | two fixed strings behind unchanged escaping |
| risk.fit | low | same generator and the same four manual clauses |
| risk.test | low | existing tests call RequestLine rather than pin its text |
| risk.security_or_contract | moderate | the ON line now states autonomy before commit, so the manuals' committed-ON proof and OFF-stop rules must survive the edit |

## Phases

### Phase 1: Update StagedAction.RequestLine wording, workflow manuals, and synced package assets

Scope:
- `agents-plugin-tool/internal/wsinbox/staged_action.go` (and `staged_action_test.go` assertions as needed)
- `agents-plugin-wsflow/rsrc/lead-workflow-manual/vanilla-whiteboard-execute.md`
- `agents-plugin-wsflow/rsrc/lead-workflow-manual/vanilla-whiteboard.md`
- `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md`
- `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`
- `agents-plugin-wsflow/rsrc/manifest.json` (tracked resource hashes), regenerated by `agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`. The embedded output in `agents-plugin-tool/internal/wspackage/generated/` is gitignored, so it is regenerated for the build and never committed.

Work items:
1. **Generator update (`staged_action.go`):** Update `StagedAction.RequestLine` for rubber-stamp ON and OFF to emit verbatim:
   - ON: `[User activated rubber-stamp ON for whiteboard topic "<topic>" — autonomously proceed with low-risk decisions until turned OFF]`
   - OFF: `[User deactivated rubber-stamp OFF for whiteboard topic "<topic>" — return to manual approval]`
   Preserve exact topic escaping/control-character sanitization, keep the fallback text per `(10652)`, and update the implementation comment (it now says the line "reports a request, never a result") to explain that the line is rendered before anyone knows whether the action applied, so the Lead still needs committed-ON proof.
2. **Workflow manual updates:** Update all four shipped resource files referencing `[User requested rubber-stamp ...]` to reference the new `[User activated rubber-stamp ON ...]` / `[User deactivated rubber-stamp OFF ...]` phrasing, rewording the "only a request" clause per `(10651)` and "delivered OFF request" per `(10653)`, and keeping each file's committed-ON source (see `## Constraints`), immediate-stop on delivered OFF, and high-risk exclusion rules unchanged. Ensure no stale `User requested rubber-stamp` literal remains in active shipped resources.
3. **Manifest and embedded asset sync:** From the repo root, run `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`, because plain generation and `--check` refuse a stale `rsrc/manifest.json`. Commit the updated manifest.
4. **Verification:**
   - From `agents-plugin-tool/`, run `go test -count=1 ./internal/wsinbox ./internal/wsrsrc` and `go test -count=1 -run 'Staged|RubberStamp|Whiteboard|HarnessWording' ./internal/wsdashboard ./internal/wsagent ./internal/wswhiteboard ./internal/mcp`. These cover the hostile-line and escaping test (`TestStagedActionTextStaysOnOneLine`), the capsule-only quote (`TestRubberStampStoresDesiredState`), manifest freshness (`TestShippedManifestUpToDate`), and the unchanged manual pins and goldens.
   - Compare the rendered ON and OFF lines with the exact `(10611)` strings once and record both in the Result. Do not add a verbatim prose-pin test (`ai-docs/manuals/testing.md`, "No verbatim prose-pin tests").
   - From the repo root, run `python3 -m unittest discover agents-plugin-wsflow/tests` and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`, and confirm zero `User requested rubber-stamp` hits in `agents-plugin-wsflow/` and `agents-plugin-tool/`.

### Result (4851c28151) - 2026-12-30

Landed:
- `StagedAction.RequestLine` emits the `(10611)` rubber-stamp ON/OFF lines; the unknown-`Kind` and nil-`On` fallback keeps its `User requested ...` text, and topic escaping is unchanged.
- The four workflow manuals cite the new lines per `(10651)` and `(10653)`, keeping their committed-ON source, OFF immediate stop, and high-risk exclusions. `rsrc/manifest.json` regenerated.

Rendered lines (topic `demo`), compared once with `(10611)`: match.
- ON: `[User activated rubber-stamp ON for whiteboard topic "demo" — autonomously proceed with low-risk decisions until turned OFF]`
- OFF: `[User deactivated rubber-stamp OFF for whiteboard topic "demo" — return to manual approval]`

Verification:
- Package assets generate and `--check`: pass. `unittest discover agents-plugin-wsflow/tests`: 285 tests OK (5 skipped).
- `go test` `wsinbox`, `wsrsrc`; targeted `Staged|RubberStamp|Whiteboard|HarnessWording` on `wsdashboard`, `wsagent`, `wswhiteboard`, `mcp`; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`: pass.
- `go vet` darwin/linux/windows on the affected packages and `git diff --check`: pass. No `User requested rubber-stamp` hit in `agents-plugin-wsflow/` or `agents-plugin-tool/`.

Review: full (correctness, fit, test, performance) at medium tier over `3d593c3c97..4851c28151`: no Critical or Important findings, no escalation. Minor, left as is: no nil-`On` rubber-stamp test case; no ON/OFF wording-swap assertion; repeated `a.On != nil` check in the fallback branch.
