---
title: "화이트보드 전용 세션 일반 질문의 사전 라우터 Explore·직접 응답 누락 버그 수정"
related:
  261216-feat-user-message-ephemeral-pre-router: original design ((5423)=a busy-lead Explore routing; (5430)=a idle-only sidecar ownership)
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 923603d9c1a8e009
completed: 2026-12-22
---

# Fix `WhiteboardFirst` conflation blocking Explore and `sidecar-direct` pre-router admission on `whiteboard_only` sessions

## Background

In `261216-feat-user-message-ephemeral-pre-router`, Owner decision `(5423)=a` established that read-only user questions must dispatch to the Explore roster in parallel even while the Lead is non-idle (busy turn, active resident children, queued mail, etc.), while Owner decision `(5430)=a` restricted whiteboard sidecar routes (`sidecar-pre` / `sidecar-direct`) to idle Leads to prevent dual-writer collisions against `whiteboard.execute`.

On live `whiteboard_only=true` sessions, however, plain read-only questions typed in the dashboard composer never reach Explore (0 ephemeral LLM calls when the Lead is non-idle) and never reach `explore_new` or `sidecar-direct` even when the Lead is idle. Two coupled backend sites conflate the UI's unconditional per-message sticky-mode stamp (`whiteboard_first: true`, set at `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-delivery.js:404` whenever `wbOnlyOn()` is active) with structured board-mutation payloads:

1. **Classifier eligibility bug (`agents-plugin-tool/internal/wsagent/router.go:146-153`, `routerInput`):**
   ```go
   if e.WhiteboardFirst || len(e.Chips)+len(e.Topics)+len(e.CloseRequests)+len(e.Mentions) != 0 || strings.Contains(text, "<wb:") {
       if allowBoard {
           if body := e.Text(); len(body) <= routerQueryMaxBytes {
               return body, false
           }
       }
       return "", false
   }
   ```
   Because `e.WhiteboardFirst` is OR-ed into the structured-board branch, every plain text question sent from a `whiteboard_only=true` page returns `explore = false` (and `"", false` when `!allowBoard`).
   - When the Lead is **non-idle**, `boardTargets` (`agents-plugin-tool/internal/wsagent/router_board.go:91-99`) returns zero sidecar targets, `explore == false` skips `exploreTargets` (`agents-plugin-tool/internal/wsagent/router_classifier.go:31-37`), and `len(targets) == 0` returns `nil` before invoking the ephemeral classifier LLM.
   - When the Lead is **idle**, `plain == false` (`router_board.go:106-121`) omits both `explore_new` and `sidecar-direct`, leaving only `{lead, sidecar-pre}`.
2. **HTTP admission bug (`agents-plugin-tool/internal/wsdashboard/router_http.go:56-79`, `commitPageMessage`):**
   ```go
   if candidate.target != nil && d.routerSessionOpen(replyID) {
       if candidate.staged.Journaled() || req.boardLinks() || req.WhiteboardFirst || strings.Contains(strings.ToLower(req.Text), "<wb:") {
           if board, ok := candidate.target.(BoardPageRoute); ok {
               commit, admit = candidate.staged.CommitBoard, board.AdmitBoard
           }
       } else {
           admit = candidate.target.Admit
       }
   }
   ```
   Because `*pageRoute` (`agents-plugin-tool/internal/wsagent/router.go:55-69`) implements both `PageRoute` and `BoardPageRoute`, and `(*pageRoute).AdmitBoard` is hard-coded to `p.target.board == boardPre && p.Admit(record)`, entering the board branch on bare `req.WhiteboardFirst` causes `sidecar-direct`, `explore_new`, and `explore_reuse` targets to be declined (`AdmitBoard` returns `false`) and silently dropped back to the Lead inbox.
3. **Why existing tests missed this:** `agents-plugin-tool/internal/wsagent/router_board_admission_test.go:66-72, 279-284` constructed plain questions via `routerQuestion()` with `WhiteboardFirst` omitted (the Go zero value is false; `agents-plugin-tool/internal/wsagent/router_test.go#L55-L57`), which does not match real frontend payloads on `whiteboard_only=true` sessions.

Verified against read-only source at `/Users/kang-sw/devenv/` develop HEAD `ee953cddd37912813ea72f53bb751b4a5c57d33b` (2026-12-22). Relative source paths below refer to that checkout; this worktree is ai-docs-only. Target sets described below assume an eligible plain question, an enabled per-session pre-router, a supported available Explore backend, roster capacity, and (for sidecar routes) startup readiness and a valid sidecar worker specification. These existing gates remain authoritative (`agents-plugin-tool/internal/wsagent/router_classifier.go#L20-L44`, `agents-plugin-tool/internal/wsagent/router_roster.go#L57-L88`, `agents-plugin-tool/internal/wsagent/router_board.go#L91-L105`, `agents-plugin-tool/internal/wsagent/router_silent.go#L187-L194`). The live zero-call observation above is Owner-reported; this fact pass verifies the static predicates rather than reproducing that session.

## Decisions

- **(6455)=a (Owner WB `pre-router-whiteboard-diagnosis`, 2026-12-22 07:12 KST):** Fix the two-site `WhiteboardFirst` conflation bug directly so bare plain questions on `whiteboard_only=true` sessions recover `explore=true` and generic `PageRoute.Admit` routing (restoring `(5423)=a` busy-lead Explore dispatch and idle `{lead, explore_new, sidecar-pre, sidecar-direct}` eligibility) while keeping `(5430)=a` idle-only sidecar ownership and structured board-input routing intact.
  - Rejected: expanding `[topic]^comment` (`Topics != nil`) into non-idle Explore (`(6455)=b`), relaxing `(5430)=a` `boardIdle` / busy `sidecar-direct` (`(6455)=c`), or closing with no fix (`(6455)=d`).
- **(6475) Separate structured board payloads from bare `WhiteboardFirst` in `routerInput` (`agents-plugin-tool/internal/wsagent/router.go:146-153`).**
  - Define structured board input strictly as `len(e.Chips)+len(e.Topics)+len(e.CloseRequests)+len(e.Mentions) != 0 || strings.Contains(text, "<wb:")`.
  - Remove `e.WhiteboardFirst ||` from that branch so a bare plain text message with `e.WhiteboardFirst == true` and no structured board fields/tags returns `query, text != ""` (`explore = true`).
  - Result for bare `WhiteboardFirst=true` plain text:
    - Lead non-idle (`!boardIdle()` / `boardModeBusy()`) or `BoardSidecarEnabled == false`: offers `{lead, explore_new}` (plus any reusable idle explorer slot per `router_roster.go:57-88`); ephemeral classifier runs and dispatches Explore in parallel with the busy Lead.
    - Lead idle with `WhiteboardOnly && BoardSidecarEnabled`: offers `{lead, explore_new, sidecar-pre, sidecar-direct}` (matching `router_board_admission_test.go:279-284`).
    - Structured board input (`Chips`, `Topics`, `CloseRequests`, `Mentions`, or `<wb:` tag): unchanged (`explore = false`; bypasses when `!allowBoard`, `sidecar-pre` only when idle, falls back to Lead when non-idle).
  - Rejected: stripping `whiteboard_first: true` in frontend JS (`dashboard-composer-delivery.js:404`), which would break sticky `whiteboard_only` folding (`whiteboard_only.go:59-71`), `<ws-ambient>` whiteboard directives (`ambient.go:88-105`), `wsinbox`, and `durable_steer` bookkeeping.
- **(6476) Separate structured board payloads from bare `req.WhiteboardFirst` in `commitPageMessage` (`agents-plugin-tool/internal/wsdashboard/router_http.go:63-69`).**
  - Remove `req.WhiteboardFirst ||` from the board-only admission check so the branch predicate is strictly:
    ```go
    if candidate.staged.Journaled() || req.boardLinks() || strings.Contains(strings.ToLower(req.Text), "<wb:") {
        if board, ok := candidate.target.(BoardPageRoute); ok {
            commit, admit = candidate.staged.CommitBoard, board.AdmitBoard
        }
    } else {
        admit = candidate.target.Admit
    }
    ```
  - Bare `WhiteboardFirst=true` plain messages therefore use `staged.Commit` + `candidate.target.Admit` for all four target families (`sidecar-pre`, `sidecar-direct`, `explore_new`, `explore_reuse`), matching the existing plain `WhiteboardFirst=false` path.
  - When admission is declined (or `candidate.target == nil`), `StagedMessage.Commit` delegates to `CommitBoard` (`agents-plugin-tool/internal/wsinbox/router.go:63-95`), publishing the original staged `wsinbox.Record` with `Entry.WhiteboardFirst == true` preserved unchanged.
  - Structured board payloads (`Journaled()`, `req.boardLinks()`, or `<wb:`) stay strictly on `staged.CommitBoard` + `BoardPageRoute.AdmitBoard` (`boardPre`-only).
  - Rejected: weakening `(*pageRoute).AdmitBoard` to accept non-`boardPre` targets (would allow structured board mutations/answers to be misrouted to `sidecar-direct` or `explore_new`).
- **(6477) Keep `dashboard-composer-delivery.js:404` untouched and omit ad-hoc `ClassifyPageInput` skip-reason logging from this narrow bugfix.**
  - `wsagent`/`wsdashboard` router code currently has no structured debug-event bridge (`appendDebugEvent` lives only in `internal/mcp`), and adding unfiltered log lines on every skipped input risks log noise on hot message paths. Keep Phase 1 focused on the exact 2-site bugfix and full regression tests.
- **(6478) [technical] Verify journal-only normalized inputs at HTTP admission separately from classifier eligibility (auto-confirmed fact-populator decision gap).** Preserve the existing Entry-only classifier contract: classify the normalized Entry, and assert journal-only inputs whose answers normalized away always fall back to Lead with the original journal policy intact and no auxiliary admission. Rejected: requiring Journaled() alone to imply explore=false or adding a journal flag to routerInput; StagedMessage.Journaled() is not carried in Entry, and CommitBoard already refuses admission when journal provenance was normalized away (agents-plugin-tool/internal/wsinbox/router.go:24-61,74-94).
- **Compatibility tier: T0 transparent.**
  - Internal Go classifier eligibility and HTTP admission predicates only. No JSON/wire field (`whiteboard_first` wire shape unchanged), MCP tool/argument, SQLite/inbox store schema, `PageRoute`/`BoardPageRoute` interface, or config surface changes (`agents-plugin-tool/internal/wsagent/router.go:55-69,146-153`, `agents-plugin-tool/internal/wsdashboard/router_http.go:56-79`, `agents-plugin-tool/internal/wsinbox/inbox.go:212-216`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Follow `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- Do NOT modify `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-delivery.js:404` or change sticky `whiteboard_only` / `<ws-ambient>` / `wsinbox` / `durable_steer` preservation of `Entry.WhiteboardFirst`.
- Do NOT relax `boardIdle()` / `boardModeBusy()` or `(5430)=a` idle-only sidecar ownership; sidecar targets (`sidecar-pre`, `sidecar-direct`) must still be withheld whenever the Lead is non-idle.
- Do NOT weaken `(*pageRoute).AdmitBoard` (`p.target.board == boardPre && p.Admit(record)`); structured board payloads must never admit `explore_new`, `explore_reuse`, or `sidecar-direct`.
- All new/modified Go tests must comply with `ai-docs/manuals/testing.md` unified wait criteria (no `time.Sleep`, `time.After`, raw timers, or `context.WithTimeout`; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must stay green).

## Prior Decisions

- 261218-feat-pre-router-session-controls-mode (6092), (6094), (6096): runtime reads the per-session pre-router flag, independent of whiteboard-only mode; preserve existing Explore isolation and fallback to Lead when isolation is unavailable — bearing: constrains
- 261216-feat-user-message-ephemeral-pre-router (2026-12-17, commit): "Merged 261216-feat-user-message-ephemeral-pre-router (impl/develop/boat-xbox-putt, ea36b3b04a..d048a90bd82c, strict T0, off by default)." — bearing: supports
- d610b5b290 (2026-12-17, commit): "Keep the original inbox path authoritative on uncertainty." — bearing: constrains
- d048a90bd8 (2026-12-17, commit): "Binary uploads and restored references must stay on the inbox path." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/router.go; agents-plugin-tool/internal/wsdashboard/router_http.go; regression tests in both packages |
| scope.surface | cross-module | wsagent classification and wsdashboard HTTP admission share existing PageRoute and BoardPageRoute contracts |
| scope.new_public_symbol | no | Phase 1 changes existing predicates and regression coverage only |
| scope.new_type_contract | no | Decisions preserve PageRoute, BoardPageRoute and WhiteboardFirst wire shape |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/router_classifier_test.go; router_board_admission_test.go; agents-plugin-tool/internal/wsdashboard/router_http_test.go and router_forward_test.go |
| complexity.reuse_points | confirmed | routerInput; commitPageMessage; wsinbox.StagedMessage.Commit and CommitBoard; existing router test fixtures |
| complexity.side_effect_risk | high | Admission transfers inbox ownership and starts concurrent auxiliary work |
| risk.correctness | high | Misclassification or declined admission can change delivery and board ownership |
| risk.fit | moderate | Two predicates must preserve existing sidecar idle and structured-input gates |
| risk.test | high | Busy and idle routing, reuse, fallback and normalized journal inputs need controlled fixtures across packages |
| risk.security_or_contract | moderate | Generic admission must remain unavailable to structured board mutations while preserving T0 field and interface contracts |

## Phases

### Phase 1: Decouple bare `WhiteboardFirst` from structured board checks in `routerInput` and `commitPageMessage` with regression coverage

1. Update `routerInput` in `agents-plugin-tool/internal/wsagent/router.go:146-153` to check only structured board payloads (`len(e.Chips)+len(e.Topics)+len(e.CloseRequests)+len(e.Mentions) != 0 || strings.Contains(text, "<wb:")`), allowing bare `e.WhiteboardFirst == true` plain text to return `query, text != ""` (`explore = true`).
2. Update `commitPageMessage` in `agents-plugin-tool/internal/wsdashboard/router_http.go:63-69` to check only `candidate.staged.Journaled() || req.boardLinks() || strings.Contains(strings.ToLower(req.Text), "<wb:")` for the `CommitBoard + BoardPageRoute.AdmitBoard` branch, routing bare `req.WhiteboardFirst == true` through `staged.Commit + candidate.target.Admit`.
3. Update `agents-plugin-tool/internal/wsagent/router_classifier_test.go:47` (which previously asserted `WhiteboardFirst=true` bypassed classification when no board register was wired) to reflect that bare `WhiteboardFirst=true` is now eligible for Explore classification while structured board payloads (`Chips`, `Topics`, `CloseRequests`, `Mentions`, `<wb:`) still bypass when `!allowBoard`.
4. Add focused regression tests in `agents-plugin-tool/internal/wsagent/` and `agents-plugin-tool/internal/wsdashboard/` covering frontend-shaped bare `WhiteboardFirst=true` messages (no chips/topics/close_requests/mentions/`<wb:`):
   - Non-idle (busy Lead) `whiteboard_only=true` + sidecar ON: classifier offers `{lead, explore_new}` (no sidecar targets), ephemeral LLM is invoked, and `explore_new` / `explore_reuse` admits via `Commit + Admit`.
   - Idle `whiteboard_only=true` + sidecar ON: classifier offers `{lead, explore_new, sidecar-pre, sidecar-direct}`, and HTTP `commitPageMessage` admits `sidecar-pre`, `sidecar-direct`, `explore_new`, and `explore_reuse` via `Commit + Admit`.
   - `whiteboard_only=true` + `BoardSidecarEnabled=false`: classifier offers `{lead, explore_new}` (no sidecar targets) and admits Explore via `Commit + Admit`.
   - Declined / fallback admission on bare `WhiteboardFirst=true`: publishes the staged record to the Lead inbox with `Entry.WhiteboardFirst == true` preserved unchanged.
   - Structured fields/tags retained in the normalized Entry (`Chips`, `Topics`, `CloseRequests`, `Mentions`, or `<wb:`): remain `explore=false`, admit only `boardPre` via `CommitBoard + AdmitBoard` when idle, and fall back to Lead with 0 classifier LLM calls when non-idle.
   - Journal-only input whose answers normalized away: classification sees only the normalized Entry; regardless of any classifier target, HTTP admission retains `CommitBoard` and the original journal policy, refuses all auxiliary admission, and publishes once to Lead ((6478); `wsinbox/router.go:74-94`). No zero-classifier-call assertion applies to journal state alone.

#### Verification

From `agents-plugin-tool/`:
- `go test -race ./internal/wsagent/ -run 'TestRouter'` — must PASS cleanly.
- `go test -race ./internal/wsdashboard/ -run 'TestRouter|TestInbox|TestCommitPageMessage|TestWhiteboard'` — must PASS cleanly.
- `go test ./internal/wstestutil/ -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` — must PASS cleanly.
- `go vet ./internal/wsagent/ ./internal/wsdashboard/` — must PASS cleanly.

### Result (32bb94e3) - 2026-12-22

Phase 1 landed in commit `32bb94e3df82` on `impl/develop/smith-iron-curse` (base `5abe72167d3b`):

- `wsagent/router.go` `routerInput`: structured board input is now only Chips/Topics/CloseRequests/Mentions/`<wb:`; bare `WhiteboardFirst=true` plain text returns `explore=true` ((6475)).
- `wsdashboard/router_http.go` `commitPageMessage`: `CommitBoard`+`AdmitBoard` only for `Journaled()`/`boardLinks()`/`<wb:`; bare `WhiteboardFirst` uses generic `Commit`+`Admit` for `sidecar-pre`, `sidecar-direct`, `explore_new`, `explore_reuse` ((6476)). Declined admission falls back to the Lead inbox with `Entry.WhiteboardFirst` preserved; journal-only normalized-away inputs retain `CommitBoard` and refuse auxiliary admission ((6478)).
- `dashboard-composer-delivery.js`, `boardIdle()`/`boardModeBusy()`, and `(*pageRoute).AdmitBoard` untouched; `(5430)=a` idle-only sidecar ownership preserved. T0: no wire/interface/store/config change.
- Tests: updated `TestRouterBypass` (bare flag no longer bypasses; structured fields/tags still bypass); added wsagent regression coverage (idle generic admission for all three fresh targets, busy `explore_new`, busy `explore_reuse` on the warm process, `BoardSidecarEnabled=false`, structured busy bypass with 0 classifier calls + idle chips `boardPre`-only, fallback preserving the flag) and wsdashboard coverage (bare accepted/declined generic admission, structured accepted via board admission, journal-only normalized-away fallback with the flag preserved, bare `whiteboard_first` removed from board-only forward references).

Verification (from `agents-plugin-tool/`, no warnings emitted):

- `go vet ./internal/wsagent/ ./internal/wsdashboard/` — PASS
- `go test -race ./internal/wsagent/ -run 'TestRouter'` — PASS (exec.locked, 15.161s)
- `go test -race ./internal/wsdashboard/ -run 'TestRouter|TestInbox|TestCommitPageMessage|TestWhiteboard'` — PASS (exec.locked, 27.144s)
- `go test ./internal/wstestutil/ -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` — PASS

Review: lead-approved `full` scope — 4/4 fresh read-only `:large` lenses (correctness, fit, test, performance) clean over `5abe72167d3b..32bb94e3df82`, no `escalation:` signals, authenticated receipts recorded.
