# Delegate Plan: 261207-bug-wb-load-more-logs-range-rows-ask-refusal-and-lockout (Track B)

## Worktree & Branch
- Worktree: `/Users/kang-sw/.ws-worktrees/devenv/agent-zesty-refocus`
- Branch: `impl/develop/edgy-dried-grope` (base `develop @ 285b2083706202418b435d4c9d2c4270ab6f658c`)
- Ticket: `ai-docs/tickets/todo/261207-bug-wb-load-more-logs-range-rows-ask-refusal-and-lockout.md`

## Objective
Implement Phase 1 of `261207-bug-wb-load-more-logs-range-rows-ask-refusal-and-lockout` per settled decision `(2868)=a` (compatibility tier `T0`):
- Fix multi-item `ask:` refusal in whiteboard "Load more logs" (`stream-range.js`, `stream.js`, `stream-navigation.js`).
- Fix `rangeBusy` / `rangeRefused` secondary-click lockouts.
- Fix sticky `focusin` click jump / top card click loss.
- Add thorough regression tests covering all failure modes under `agents-plugin-tool/internal/wswhiteboard/`.

## Boundaries & Constraints
- Read the full ticket (`ai-docs/tickets/todo/261207-bug-wb-load-more-logs-range-rows-ask-refusal-and-lockout.md`) and every matching Implementation Conventions manual from `AGENTS.md` before editing (`dashboard-style.md`, `testing.md`, `performance.md`, `release-compatibility.md`, `shipped-surface-boundary.md`).
- Touch ONLY files under `agents-plugin-tool/internal/wswhiteboard/` (specifically `assets/stream-range.js`, `assets/stream.js`, `assets/stream-navigation.js`, and tests under `internal/wswhiteboard/`). Do NOT touch `wsdashboard/`, `cmd/ws-mcp/`, `wsi18n/`, `frontend/`, or any other package (strict zero-overlap with concurrent Office PC work).
- Keep all edited files LF-only, `<40,960 B`, zero new `time.Sleep`/`time.After` in Go tests.
- Do NOT move or close the ticket file (the lead will run independent `code-review-lite` and close the ticket on landing).
- Do NOT merge, push, or release the worktree.

## Verification
Run from `agents-plugin-tool/`:
1. `go test -race ./internal/wswhiteboard/...`
2. Any JS/browser tests in `internal/wswhiteboard` (run explicitly and report pass counts)
3. `GOOS=windows go vet ./internal/wswhiteboard/...`

## Completion
Commit the fix + regression tests on `impl/develop/edgy-dried-grope` using `ws/git.commit` with `updated_tickets: ["261207-bug-wb-load-more-logs-range-rows-ask-refusal-and-lockout"]` and a clear `## AI Context`, then return a `delegate-report` containing the commit SHA, exact changed paths, verification commands/output, and any follow-ups.
