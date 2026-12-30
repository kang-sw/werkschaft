---
title: 화이트보드 러버스탬프 ON/OFF 활성화 전달 문구 명확화
related:
  261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions: supersedes decision (10007) wording
---

# Clarify Whiteboard Rubber-Stamp ON/OFF Activation Delivery Wording

## Background

In `261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions` (decision `(10007)`), `wsinbox.StagedAction.RequestLine` (`agents-plugin-tool/internal/wsinbox/staged_action.go`) was written to emit `[User requested rubber-stamp ON for whiteboard topic "<topic>"]` and `[User requested rubber-stamp OFF (return to manual approval) for whiteboard topic "<topic>"]` because the prompt line is assembled before harness delivery acceptance and post-acceptance SQLite persistence (`ApplyStagedActions` / `writeRubberStampsLocked`).

In dogfood use, the ON line sounds tentative (`requested`) and — unlike the OFF line — omits any explicit cue telling the Lead what autonomous handling is authorized, causing models to hesitate or re-ask for manual approval even after the user enables rubber-stamp. Code audit confirmed:
- Held, cancelled, or dropped messages are never delivered to the Lead, so the only non-committed delivery edge case is a rare post-delivery SQLite write failure (or an out-of-order accepted OFF), which is already guarded independently by requiring committed ON proof from `board_index` (`rubber_stamp: true`) / fresh `whiteboard.query` before autonomous action (and immediate stop on any delivered OFF regardless of marker).
- Standing quotes are stored as opaque text in SQLite with no exact-string parser or prefix check in `whiteboard.update` or `whiteboard.execute`.
- Exact literal search for `User requested rubber-stamp` hits only 4 tracked workflow manual files (`agents-plugin-wsflow/rsrc/lead-workflow-manual/vanilla-whiteboard-execute.md`, `vanilla-whiteboard.md`, `whiteboard-execute.md`, and `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`), plus the Go generator (`staged_action.go`) and mirrored/embedded package assets. No frontend source, i18n table, or Go test pins the raw English sentence (tests call `RequestLine` directly).

## Decisions

- **(10611) Clarify delivered ON/OFF rubber-stamp wording (supersedes `(10007)` wording).** Change the delivered staged-action lines to explicit activation + standing low-risk autonomy wording:
  - ON: `[User activated rubber-stamp ON for whiteboard topic "<topic>" — autonomously proceed with low-risk decisions until turned OFF]`
  - OFF: `[User deactivated rubber-stamp OFF for whiteboard topic "<topic>" — return to manual approval]`
  Keep the `board_index` (`rubber_stamp: true`) committed-ON verification guardrail, immediate autonomy stop on any delivered OFF regardless of marker, and all high-risk exclusions (Ship Final Gate / release publish, destructive or irreversible operations, breaking compatibility boundaries, Approval Protocol boundaries, merged-work final `check`).
  Rejected: (b) keeping "requested" with an appended autonomy suffix (retains tentative wording that can prompt needless manual confirmations); (c) leaving the current wording unchanged.

## Open Decision Queue

Last ID: (10620)

- (10618) [open] [technical] Update `wsinbox.StagedAction.RequestLine` (`agents-plugin-tool/internal/wsinbox/staged_action.go`) to emit the exact (10611) ON/OFF strings while keeping existing markup/control-character escaping, hostile-line sanitization, and bounded typed-quote filtering unchanged; update all four workflow manual files (`agents-plugin-wsflow/rsrc/lead-workflow-manual/vanilla-whiteboard-execute.md`, `vanilla-whiteboard.md`, `whiteboard-execute.md`, `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`) to cite the new strings while retaining committed-ON `board_index` verification and OFF immediate-stop rules; sync mirrored/embedded package assets (`scripts/generate-package-assets.py`) — over modifying standing-quote storage/validation or relaxing the `board_index` `rubber_stamp: true` verification rule.
- (10619) [open] [announced] Place this change in a single T0 `feat` ticket `261230-feat-wb-rubber-stamp-activation-phrase` with no Compat Ledger row (opaque standing quotes, zero DB migration, zero wire/parser/frontend/i18n change; existing stored quotes remain valid) — per `ai-docs/manuals/release-compatibility.md` and `261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions` T0 boundary.
- (10620) [open] [policy] Promote `261230-feat-wb-rubber-stamp-activation-phrase` locally to `ready/` (fact-grounding + Sage review) and hand off via RTM for execution?
  - Context: Blast radius is 5 primary files (1 Go generator + 4 workflow manuals) plus synced package assets and tests, with T0 compatibility and `(10611)=a` settled.
  - (a) (Recommended) Promote locally to `ready/` and hand off via RTM for execution.
  - (b) Park in `todo/` backlog for now.

## Constraints

- **Compatibility (T0):** Strictly T0 additive/compatible vs `v0.57.1`. Standing quotes remain opaque text in SQLite; existing stored quotes require no migration and continue working untouched; no Compat Ledger row required.
- **Security & spoofing guardrails preserved:**
  - Escaping of markup/control characters in `RequestLine` and bounded typed-quote filtering remain intact (keep hostile-line tests in `staged_action_test.go` passing).
  - Workflow manuals must continue requiring committed ON proof from `board_index` (`rubber_stamp: true`) / fresh `whiteboard.query` before autonomous action (preventing prompt spoofing and post-delivery DB commit failure drift), and immediate stop on any delivered OFF regardless of marker.
- **Out of scope:** No frontend UI changes, no `wsi18n` table edits, no changes to `whiteboard.update`/`whiteboard.execute` standing-quote parsing or DB commit ordering.
- **Convention:** `ai-docs/manuals/shipped-surface-boundary.md`
- **Convention:** `ai-docs/manuals/skill-authoring.md`
- **Convention:** `ai-docs/manuals/wsflow-mirroring.md`
- **Convention:** `ai-docs/manuals/release-compatibility.md`
- **Convention:** `ai-docs/manuals/testing.md`

## Phases

### Phase 1: Update StagedAction.RequestLine wording, workflow manuals, and synced package assets

Scope:
- `agents-plugin-tool/internal/wsinbox/staged_action.go` (and `staged_action_test.go` assertions as needed)
- `agents-plugin-wsflow/rsrc/lead-workflow-manual/vanilla-whiteboard-execute.md`
- `agents-plugin-wsflow/rsrc/lead-workflow-manual/vanilla-whiteboard.md`
- `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md`
- `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`
- Any mirrored/embedded package assets regenerated by `scripts/generate-package-assets.py` (and package-mirror contract checks per `ai-docs/manuals/wsflow-mirroring.md`).

Work items:
1. **Generator update (`staged_action.go`):** Update `StagedAction.RequestLine` for rubber-stamp ON and OFF to emit verbatim:
   - ON: `[User activated rubber-stamp ON for whiteboard topic "<topic>" — autonomously proceed with low-risk decisions until turned OFF]`
   - OFF: `[User deactivated rubber-stamp OFF for whiteboard topic "<topic>" — return to manual approval]`
   Preserve exact topic escaping/control-character sanitization and update the implementation comment to reference `(10611)` while explaining why committed-ON proof remains checked via `board_index`.
2. **Workflow manual updates:** Update all four shipped resource files referencing `[User requested rubber-stamp ...]` to reference the new `[User activated rubber-stamp ON ...]` / `[User deactivated rubber-stamp OFF ...]` phrasing, keeping the `board_index` `rubber_stamp: true` committed-ON requirement, immediate-stop on delivered OFF, and high-risk exclusion rules unchanged. Ensure no stale `User requested rubber-stamp` literal remains in active shipped resources.
3. **Mirrored/embedded asset sync:** Run `python scripts/generate-package-assets.py` (or the repo's mirroring sync per `wsflow-mirroring.md`) and verify zero drift between canonical `agents-plugin-wsflow/rsrc/` and embedded/packaged assets.
4. **Verification:**
   - Run targeted Go tests: `go test -count=1 ./internal/wsinbox ./internal/wsdashboard ./internal/wsagent ./internal/wswhiteboard` (confirming `staged_action_test.go` hostile-line/escaping tests, `wsdashboard/staged_action_test.go`, `wsagent/staged_inputs_test.go`, and embedded-asset parity tests pass).
   - Run `python scripts/generate-package-assets.py --check` (or equivalent mirroring/package contract test per `wsflow-mirroring.md`) and confirm zero stale `User requested rubber-stamp` hits in `agents-plugin-wsflow/` and `agents-plugin-tool/` (excluding historical `.done/` tickets/archive).
