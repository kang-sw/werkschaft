---
title: "tickets.close 직후 git.status impl_ticket: missing 오탐 경고 제거 (closing 상태 도입)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2c70d38c74e15d02
sage-review-completeness-reviewed: 2c70d38c74e15d02
completed: 2026-12-14
---

# Suppress false-positive git.status impl_ticket missing nudge after tickets.close

## Background

When an implementation worker finishes a ticket on an `impl/<base>/<suffix>` branch and calls `ws/tickets.close`, `wsdoc.TicketsClose` (`agents-plugin-tool/internal/wsdoc/tickets_mutate.go`) stages the ticket move from `ai-docs/tickets/{idea,todo,ready}/<stem>.md` into `ai-docs/tickets/.done/<stem>.md` or `ai-docs/tickets/.dropped/<stem>.md` (and optionally appends `## Resolution`) without committing.

If the worker (or lead/selector) calls `ws/git.status` before committing that staged close, `handleGitStatus` (`agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go`) calls `activeImplTicket` (`agents-plugin-tool/internal/mcp/server_git.go`) without passing `result.ChangedFiles`. Because `activeImplTicket` only scans `idea/`, `todo/`, and `ready/`, it finds 0 matches and emits a false-positive `impl_ticket.state: "missing"` plus `implTicketMissingNudge` ("current branch is impl/* but no active ticket matches; inspect before selecting another ticket", `agents-plugin-tool/internal/mcp/server_git.go#L31`), causing unnecessary friction right before the closing commit.

## Decisions

- **Approach A — Introduce `impl_ticket.state: "closing"` for staged close moves + 1-line `ticket-selector.md` rule (`(2980)=a`):**
  - Keep `activeImplTicket` active-directory matching (`idea/`, `todo/`, `ready/`) as the primary lookup. Only when active matches are `0`, inspect the already-fetched `wsgit.StatusResult.ChangedFiles` for staged close moves targeting `ai-docs/tickets/.done/<stem>.md` or `ai-docs/tickets/.dropped/<stem>.md` whose `<stem>` matches the `impl/*` branch suffix via `matchImplTicketStems`.
  - Detect both staged move shapes produced by `git status --porcelain=v2 --branch`:
    1. **Type `2` staged rename:** `IndexStatus == "R"` with `OldPath` matching `ai-docs/tickets/{idea,todo,ready}/<stem>.md` and `Path` matching `ai-docs/tickets/{.done,.dropped}/<stem>.md` for the same `<stem>`.
    2. **Split type `1` `D` + `A`:** occurs when `TicketsClose` appends a large `## Resolution` relative to a small ticket body and drops git rename similarity below threshold. Match when `ChangedFiles` contains both a staged deletion (`IndexStatus == "D"`) of `ai-docs/tickets/{idea,todo,ready}/<stem>.md` and a staged addition (`IndexStatus == "A"`) of `ai-docs/tickets/{.done,.dropped}/<stem>.md` for the same `<stem>`.
  - **Cardinality (fail closed):**
    - `1` matching closing stem -> return `implTicketStatus{State: "closing", Stem: stem, Path: newPath, Status: ".done" | ".dropped"}` with `Owner: nil` (`handleGitStatus` continues populating `Owner` only when `State == "active"`).
    - Stems are deduplicated before counting: an `R` entry and a `D` + `A` pair for the same `<stem>` count as one closing stem.
    - `>1` distinct matching closing stems -> return `implTicketStatus{State: "ambiguous"}` (retaining `implTicketAmbiguousNudge`).
    - `0` matching closing stems -> preserve `implTicketStatus{State: "missing"}` and `implTicketMissingNudge`.
  - **JSON & text response contract (literal):**
    ```json
    {
      "impl_ticket": {
        "state": "closing",
        "stem": "261214-feat-example",
        "path": "ai-docs/tickets/.done/261214-feat-example.md",
        "status": ".done"
      }
    }
    ```
    - `nudge` is omitted (`implTicketNudge` returns `""` for `"closing"`), and `owner` is omitted (`Owner == nil`).
    - `formatGitStatusWithImplTicket` formats `State == "closing"` as:
      ```text
      closing ticket: <stem> (<status>)
      ```
      (mirroring `active ticket: <stem> (<status>)\n`, with no `nudge:` line).
  - **Playbook contract (`agents-plugin-wsflow/rsrc/ticket-selector/ticket-selector.md`):**
    - Add a 1-line `closing` stop branch alongside the existing `active` / `missing` / `ambiguous` dispatch rules: when `impl_ticket.state` is `closing`, stop without selecting another ticket (preserving `Never pick another ticket after an impl_ticket stop`) and report that the branch's ticket (`<stem>`, `<status>`) is already staged for close and awaits commit/merge. Keep wording host-neutral and downstream-first.
    - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`ticket-selector/ticket-selector.md` SHA-256 entry).
    - Leave `agents-plugin-wsflow/rsrc/ticket-batch-selector/ticket-batch-selector.md` unchanged (it already stops whenever `impl_ticket` is present regardless of `state`).
  - **Compatibility Tier — T0 (transparent):**
    - `agents-plugin-tool/internal/mcp/tools_generated.go` (`git.status` `ReturnShape`) keeps `implTicketStatus.state` as `string` unchanged.
    - Old binaries never emit `state: "closing"`, while new binaries embed both the updated `internal/mcp/server_git.go` logic and the updated `agents-plugin-wsflow/rsrc/ticket-selector/ticket-selector.md` via `wsrsrc` together. No on-disk store shape or cross-version wire break occurs.
  - **Rejected:**
    - *Approach B1 (`state: "missing"` while omitting nudge)* — violates `ticket-selector.md` (`missing`/`ambiguous` branch requires quoting the `git.status(format: "text")` nudge line verbatim).
    - *Approach B2 (`impl_ticket: nil` on staged close)* — causes `ticket-selector.md` and `ticket-batch-selector.md` to treat the branch as having no branch ticket and proceed to select another ticket.
    - *Approach B3 (`state: "active"` with `status: ".done"`)* — mislabels a closing ticket as active and triggers `handleGitStatus` ownership lookup (`State == "active"`) on a closed ticket.
    - *Scanning committed `.done/` / `.dropped/` files on disk* — would hide real `missing` nudges on stale or reused branches after the closing commit has already landed.

## Constraints

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/skill-authoring.md`
  - `ai-docs/manuals/wsflow-mirroring.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Zero extra I/O on the `git.status` hot path:** Closing detection MUST operate solely on the in-memory `wsgit.StatusResult.ChangedFiles` slice already returned by `s.gitClient().Status(...)`. Never add filesystem walks of `.done/`/`.dropped/` or extra `git` subprocess calls.
- **Strict staged-close boundary:**
  - Active (`idea`/`todo`/`ready`) matches always take precedence over staged close entries.
  - Already-committed `.done/`/`.dropped/` tickets (clean tree), unstaged-only edits, or a staged `.done/`/`.dropped/` addition without a matching staged removal from `idea`/`todo`/`ready` (unless it is a staged `R` rename from an active dir) MUST still resolve to `state: "missing"` with `implTicketMissingNudge`.
- **Manifest & package-asset integrity:** Updating `agents-plugin-wsflow/rsrc/ticket-selector/ticket-selector.md` invalidates its hash in `agents-plugin-wsflow/rsrc/manifest.json`; regenerate the manifest and pass `generate-package-assets.py --check` plus `agents-plugin-wsflow/tests`.
- **Host-neutral verification (`(3909)=a`):** Never hardcode machine-specific `exec.lock_profiles` names. Check local `exec.lock_profiles` via `ws/config.get` / `local-machine-context.local.md` and omit `profile` on `ws/exec.locked` when no remote offload profile is configured.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 260911-feat-impl-derivation-hardening-branch-aware-select (2026-09-11, Decisions): "git.status carries the impl active-ticket context; no new tool or query mode. ... scans only the active inventory (idea/, todo/, ready/) ... JSON adds an optional top-level impl_ticket object with state: active|missing|ambiguous" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | server_git.go, server_dispatch_git_worktree.go, ticket-selector.md, manifest.json, server_stdio_git_test.go |
| scope.surface | cross-module | mcp git.status output plus shipped wsflow ticket-selector playbook |
| scope.new_public_symbol | no | new state string value only; no exported symbol |
| scope.new_type_contract | yes | impl_ticket.state gains closing value (implTicketStatus.State stays string) |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/server_stdio_git_test.go (TestActiveImplTicketAndGitStatusFormatting, TestServeStdioGitStatusImplTicketContract) |
| complexity.reuse_points | confirmed | matchImplTicketStems in impl_identity.go, wsgit.StatusResult.ChangedFiles IndexStatus/OldPath |
| complexity.side_effect_risk | moderate | ticket-selector dispatch and manifest hash change; handler-only otherwise |
| risk.correctness | moderate | porcelain v2 R vs split D+A close shapes and cardinality fail-closed rules |
| risk.fit | low | follows existing active/missing/ambiguous state pattern in server_git.go |
| risk.test | moderate | needs real staged-close git fixtures for both move shapes |
| risk.security_or_contract | moderate | git.status wire contract and shipped playbook text (T0 declared) |

## Phases

### Phase 1: Add impl_ticket closing state, ticket-selector rule, and regression tests

Implement Approach A across the MCP `git.status` handler, shipped `ticket-selector` playbook, manifest, and regression tests:

1. **`agents-plugin-tool/internal/mcp/server_git.go` & `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go`:**
   - Pass `result.ChangedFiles` from `handleGitStatus` into `activeImplTicket` (or a small helper invoked when active matches are `0`). If `activeImplTicket`'s signature changes, update its existing test call sites in `server_stdio_git_test.go` as well.
   - Model the `ai-docs/tickets/<dir>/<stem>.md` path parsing on `wsgit.parseTicketNameStatus` / `ticketChangeForPath` (`agents-plugin-tool/internal/wsgit/git_ticket_changes.go`), but do not call them (they run their own `git diff --cached`, which the zero-extra-I/O constraint forbids). Porcelain v2 paths are repo-root-relative with forward slashes.
   - Implement staged close-move detection for both `IndexStatus == "R"` (`OldPath` in `ai-docs/tickets/{idea,todo,ready}/<stem>.md` -> `Path` in `ai-docs/tickets/{.done,.dropped}/<stem>.md`) and split `IndexStatus == "D"` + `IndexStatus == "A"` pairs for the same `<stem>` matching the branch suffix via `matchImplTicketStems`.
   - Normalize path separators (`filepath.ToSlash` / forward-slash paths from git porcelain v2) so Windows and Unix behave identically.
   - Return `State: "closing"`, `Stem`, `Path`, `Status` (`".done"` or `".dropped"`) on a unique match, `State: "ambiguous"` on `>1` distinct matches, and `State: "missing"` on `0` matches.
   - Update `formatGitStatusWithImplTicket` to emit `closing ticket: %s (%s)\n` when `implTicket.State == "closing"` (with no `nudge:` line). Confirm `handleGitStatus` leaves `implTicket.Owner` nil for `"closing"`.
2. **`agents-plugin-wsflow/rsrc/ticket-selector/ticket-selector.md` & `agents-plugin-wsflow/rsrc/manifest.json`:**
   - Add the 1-line `closing` stop branch to `ticket-selector.md` alongside the existing `impl_ticket.state` rules (keeping the prompt host-neutral and downstream-first).
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` with `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` (or `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`).
3. **`agents-plugin-tool/internal/mcp/server_stdio_git_test.go`:**
   - Add unit and stdio `git.status` (JSON + text) regression tests covering:
     - Staged `tickets.close` rename (`R`) to `.done/` and `.dropped/` -> `state: "closing"`, `stem`, `path`, `status`, empty `nudge`, nil `owner`, text line `closing ticket: <stem> (<status>)` with no `nudge:`.
     - Split staged `D` + `A` close move (same stem from `idea`/`todo`/`ready` to `.done`/`.dropped`) -> `state: "closing"`. Produce this shape deterministically with `git config status.renames false` in the fixture repo (or a hand-built `wsgit.StatusResult` in a unit test), not by relying on rename-similarity thresholds.
     - Already-committed `.done/` / `.dropped/` ticket on a clean `impl/*` branch -> `state: "missing"` + `implTicketMissingNudge`.
     - Staged `A` in `.done/` without a matching staged `D` from an active directory -> `state: "missing"`.
     - `>1` distinct matching staged closing stems -> `state: "ambiguous"` + `implTicketAmbiguousNudge`.
     - Active ticket match taking precedence over an unrelated staged close move -> `state: "active"`.
4. **Verification:**
   - Fast narrow checks via `ws/exec.shell`:
     - `go test ./internal/mcp -count=1 -run 'TestActiveImplTicket|TestServeStdioGitStatus'`
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
     - `python3 -m unittest discover agents-plugin-wsflow/tests`
   - Package `-race` verification via host-neutral `ws/exec.locked` (checking local `exec.lock_profiles` and omitting `profile` when none is configured):
     - `go test -race -count=1 -timeout 40m ./internal/mcp ./internal/wsrsrc` (full `./internal/mcp` `-race` takes ~20m, beyond Go's 10m default timeout; use `set -o pipefail` when piping to a log)
   - **Done when:** every check above passes and the new regression cases in step 3 are present.

### Result (2c6c2db) - 2026-12-14

- Landed: `activeImplTicket` takes the already-fetched `ChangedFiles` (8ab7c22). When no active ticket matches, `stagedCloseImplTicket` (`agents-plugin-tool/internal/mcp/server_git.go`) detects staged close moves in memory only, either as a porcelain v2 `R` rename or a split `D` + `A`. It returns `state: "closing"` with `stem`, `path`, and `status` (`.done`/`.dropped`), with no nudge and no owner. More than one matching stem, or one stem closing to both `.done` and `.dropped`, returns `ambiguous`. No match keeps `missing`. Text output shows `closing ticket: <stem> (<status>)` (ab3bda6). `ticket-selector.md` gained the `closing` stop branch and `manifest.json` was regenerated (e03b432). Regression tests are `TestActiveImplTicketClosingAndEdgeCases` and `TestServeStdioGitStatusClosingContract` (2c6c2db).
- Verification: `go test ./internal/mcp -count=1 -run 'TestActiveImplTicket|TestServeStdioGitStatus'` passes, and passes under `-race` too. `generate-package-assets.py --check` passes. `python3 -m unittest discover agents-plugin-wsflow/tests` passes (251 tests, 5 skipped). `go vet ./internal/mcp` and `GOOS=windows go vet ./internal/mcp` are clean. `go test -race -count=1 -timeout 40m ./internal/wsrsrc` passes. Full `./internal/mcp` `-race` failed both times, never in this change's tests. Run 1 hit the 40m timeout while the daemon restarted, and only the last 40 log lines were kept, so the hung test is unknown. Run 2 (2325s) failed only `TestWatermarkLandedMergeHandoffMatrix/release`, where a ThreadSanitizer runtime CHECK crash (`tsan_rtl.cpp:94`) made a child `git rev-parse` exit 66. That test passes alone under `-race`.
- Decisions: the ambiguity test uses the same stem closing to both `.done` and `.dropped`. Building two different stems with the same `wskey.Derive(stem, 3)` suffix isn't practical; the code path for more than one distinct stem was checked by review. The stdio split `D` + `A` case sets `git config status.renames false` so git reports a delete plus an add rather than a rename. Path matching is strictly repo-root `ai-docs/tickets/<dir>/<stem>.md`.
- Review: code-review-lite and code-review-performance:medium both clean.
