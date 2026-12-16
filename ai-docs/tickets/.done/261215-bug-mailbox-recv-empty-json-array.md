---
title: 빈 메일함 조회(mailbox.recv)가 빈 배열 대신 JSON null을 반환하는 버그 수정
related:
  260913-test-mailbox-and-landing-gate-coverage-gaps: follow-up (deferred nil-vs-empty recv note)
  261206-feat-ws-doc-go-struct-return-type-codegen: follow-up (preserved runtime null while ReturnType stayed array)
  261214-chore-mcp-schema-diet-git-worktree-notes-mailbox: sibling (also edits toolsot/09_mailbox.d.ts; textual merge overlap only)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1f4c87310dc0b12b
sage-review-completeness-reviewed: 1f4c87310dc0b12b
completed: 2026-12-16
---

# Fix mailbox.recv returning JSON null instead of empty array []

## Background

Calling `ws.mailbox_recv()` inside `ws/do` (or calling `mailbox.recv` directly with `format: "json"`) returns JSON `null` when the session's inbox is empty. Because `ws/do` auto-injects `format: "json"` for structured tools (`agents-plugin-tool/internal/mcp/do_tool.go:121-122`), `json.Unmarshal("null", ...)` yields Go `nil` (`do_tool.go:635-638`), which surfaces in JS as `undefined`/`null` and crashes scripts with `TypeError: Cannot read property 'length' of undefined`. This contradicts the published TypeScript catalog signature `mailbox_recv(): Record<string, unknown>[]` (`agents-plugin-tool/internal/mcp/toolsot/09_mailbox.d.ts:56`).

Root cause chain (verified against current HEAD):
- `handleMailboxRecv` (`agents-plugin-tool/internal/mcp/mailbox_tools.go:252,269-271`) passes `drained` from `claimMail` (`mailbox_tools.go:295,320,333-337`) -> `Tx.ClaimQueue` (`agents-plugin-tool/internal/wsmailbox/queue_holds.go:110-122`), which returns a nil `[]wsmailbox.Envelope` slice when the map key is absent.
- `labelEnvelopes` (`agents-plugin-tool/internal/mcp/mailbox_legend.go:64-67`, single caller at `mailbox_tools.go:270`) preserves `nil`, and `toolJSONResponse` (`internal/mcp/server_util.go:98-107`) marshals it as literal `"null"`.
- Sibling array-root mailbox tools already emit `[]` when empty: `mailbox.history` initializes `out := []mailboxHistoryOut{}` (`mailbox_history.go:219`) and `mailbox.workspace_peers` explicitly normalizes `if rows == nil { rows = []wsdashboard.SessionPeer{} }` (`mailbox_workspace_peers.go:24-26`).
- Meanwhile, `toolsot/09_mailbox.d.ts:43` declares `@returnsGo wsmailbox.Envelope[] | null` (causing `tools_generated.go:1171` to record `ReturnShape: "Envelope[] | null\n..."` while `ReturnType` remains `Record<string, unknown>[]`; `testdata/return-shapes/baseline.json:99,276,453` hashes only the pre-`ReturnShape` detail JSON/text and `return_types`), three existing empty-recv tests (`agent_mail_routing_test.go:263`, `lead_mail_test.go:272`, `session_mail_access_test.go:50`) accept both `"null"` and `"[]"`, and two return-shape contract tests (`return_shape_bound_test.go:108-115`, `return_shape_struct_test.go:126-146`) explicitly require `"null"` on empty `mailbox.recv`.
- Secondary audit target in the same file group (`mailbox_groups.go:445`): verified that `mailGroupMembersOut` (`agents-plugin-tool/internal/mcp/mailbox_groups.go:404-416`) allocates `out := make([]mailGroupMemberOut, 0, len(members))`, so empty `to`/`cc` slices are already non-nil and marshal as `[]`, matching `09_mailbox.d.ts:180`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Compatibility tier: T0 transparent** (`ai-docs/manuals/release-compatibility.md`, patch allowed). Runtime JSON output now matches the already-declared TS array return type `Record<string, unknown>[]`. Go callers unmarshaling JSON `"[]"` into `[]wsmailbox.Envelope` (e.g., `agent_mail_routing_test.go:164-168`) behave identically on old and new binaries (`len == 0`); JS/`ws/do` callers checking `.length` or iterating stop crashing; text-mode output (`"no unread mail\n"`, `mailbox_tools.go:272-274`) and daemon-internal mail delivery (`lead_mail.go:441,632`) remain untouched. The shipped Claude mod's JSON recv parser already treats both bodies as empty (`agents-plugin-wsflow/hooks/claude-mod/watcher.ts:309-311` `parseRecvText`: `'null'` short-circuits to `[]`, and `[]` parses to an empty array), so mixed mod/binary versions behave identically.
- **Testing rule:** new/modified tests follow the unified wait criteria in `ai-docs/manuals/testing.md` (no new sleeps/timeouts; the empty-recv assertions need no waits).
- **Host-neutral verification:** do not hardcode machine-local remote profile names; run verification via a configured remote profile from `exec.lock_profiles` when available, else local `ws/exec.locked`.
- **Keep scope tight:** do not change `mailbox.recv` text output, daemon mail-delivery internals, or unrelated `mailbox.lookup_peers` nullable fields.

## Decisions

- **Direction: runtime follows the published array contract.** Empty `mailbox.recv` JSON becomes `[]` and the `| null` `@returnsGo` branch is removed. 261206-feat-ws-doc-go-struct-return-type-codegen declared `Envelope[] | null` only to document the then-current runtime bytes inside a codegen ticket that was scoped not to change runtime output; it did not choose `null` as the intended contract. This ticket is the declared follow-up, and 260913-test-mailbox-and-landing-gate-coverage-gaps deferred the nil-vs-empty note to it.
- **Normalization site: `labelEnvelopes`.** `labelEnvelopes` (`mailbox_legend.go:60-67`) is documented as "envelopes as the structured mailbox.recv response shows them", has a single caller (`mailbox_tools.go:270`), and its explicit `if envelopes == nil { return nil }` branch is the line that keeps the nil. Retire that branch so the function always returns a non-nil slice (e.g., `[]wsmailbox.Envelope{}` for empty input). Rejected: an extra guard in `handleMailboxRecv` - it would leave the nil-preserving branch in place and add a second guard for the same rule. Rejected: normalizing in `claimMail` or `Tx.ClaimQueue` - both are shared with daemon delivery, and prior decision 0bfe1052 keeps `claimMail` unchanged.
- **Keep toolgen's `@returnsGo ... | null` support.** `internal/mcp/toolgen` keeps nullable-root parsing (`return_shape.go:18,246`) and its synthetic fixture tests (`return_shape_test.go:186-194,525`) even though `mailbox.recv` was the only live consumer. It is a general codegen capability with its own coverage. Removing it is unrelated churn, which the keep-scope-tight constraint excludes. Rejected: retiring the nullable-root support in this ticket.

## Prior Art

- `agents-plugin-tool/internal/mcp/mailbox_workspace_peers.go:24-26` (`if rows == nil { rows = []wsdashboard.SessionPeer{} }`)
- `agents-plugin-tool/internal/mcp/mailbox_history.go:219` (`out := []mailboxHistoryOut{}`)

## Prior Decisions

- 261206-feat-ws-doc-go-struct-return-type-codegen (2026-12-06, Result): "empty `mailbox.recv` explicitly declares `wsmailbox.Envelope[] | null`. Neither changes runtime bytes or the 61 count." — bearing: constrains
- ca5403d7 (2026-12-04, commit): "T0: bare mail-from addresses, stored history.Counterparty, peer filters and ring linking remain unchanged; optional registration branch is derived display evidence, never routing authority." — bearing: constrains
- 0bfe1052 (2026-11-16, commit): "Keep claimMail and its lock/write-before-delivery ownership unchanged: shared identity access must not create another delivery loop, record or queue." — bearing: constrains
- be127052 (2026-11-11, commit): "mailbox.recv's drain moved into Server.claimMail (queues, correspondents, history) and both callers use it, so a claim by either is gone for the other" — bearing: constrains
- 261106-feat-mailbox-history-ring (2026-11-06, Result): "Recv entries follow recv's returned order (its stable `SentAt` sort), which keeps each queue's order and matches what the session saw." — bearing: constrains
- 261017-bug-claude-mailbox-mod-post-drain-robustness (2026-10-17, Decisions): "A non-empty recv text that does not parse as a JSON array is submitted raw inside the batch framing." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/{mailbox_legend.go,toolsot/09_mailbox.d.ts,tools_generated.go,agent_mail_routing_test.go,lead_mail_test.go,session_mail_access_test.go,return_shape_bound_test.go,return_shape_struct_test.go,do_tool_test.go} |
| scope.surface | public-interface | mailbox.recv JSON payload for empty inbox changes from null to [], and ReturnShape changes from Envelope[] \| null to Envelope[] |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | existing ReturnType Record<string, unknown>[] unchanged; ReturnShape aligns from Envelope[] \| null to Envelope[] |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/{agent_mail_routing_test.go,lead_mail_test.go,session_mail_access_test.go,return_shape_bound_test.go,return_shape_struct_test.go,do_tool_test.go} |
| complexity.reuse_points | confirmed | existing slice normalization in mailbox_workspace_peers.go#L24-L26 and ws/do test helpers doTestServer/runDo/doValue in do_tool_test.go#L28-L63 |
| complexity.side_effect_risk | moderate | changes empty mailbox.recv JSON wire payload from null to [] for direct MCP and ws/do callers while leaving text mode and ClaimQueue unchanged |
| risk.correctness | low | single nil-to-empty slice change in labelEnvelopes plus toolgen regeneration |
| risk.fit | low | aligns runtime JSON output with published ReturnType Record<string, unknown>[] and sibling array tools |
| risk.test | moderate | five existing mcp tests allow or assert null on empty recv and require updates alongside a new ws/do regression test |
| risk.security_or_contract | moderate | modifies public MCP JSON wire output for empty mailbox.recv from null to [] as a T0 patch fix; requires return-shape contract alignment |

## Phases

### Phase 1: Normalize empty mailbox.recv JSON output to [] and align catalog, baseline, and tests

1. **Runtime empty-slice normalization:**
   - In `labelEnvelopes` (`mailbox_legend.go:64-67`), replace the nil-preserving branch so an empty or nil input returns a non-nil empty slice. `handleMailboxRecv`'s JSON path (`mailbox_tools.go:269-271`) then always marshals an empty inbox as `[]`, never `null`. Leave text mode (`"no unread mail\n"`, `mailbox_tools.go:272-274`), `claimMail`, and `Tx.ClaimQueue` unchanged. Update the `labelEnvelopes` doc comment if it mentions nil.
   - Verified: `mailGroupMembersOut` (`agents-plugin-tool/internal/mcp/mailbox_groups.go:404-416`) already initializes `out := make([]mailGroupMemberOut, 0, len(members))` so empty `to`/`cc` slices cannot be nil and already marshal as `[]`.
2. **Catalog & return-shape baseline alignment:**
   - Update `agents-plugin-tool/internal/mcp/toolsot/09_mailbox.d.ts:43` from `@returnsGo wsmailbox.Envelope[] | null` to `@returnsGo wsmailbox.Envelope[]`.
   - Regenerate `agents-plugin-tool/internal/mcp/tools_generated.go` (`go generate .` from `agents-plugin-tool/internal/mcp`); `testdata/return-shapes/baseline.json` (`doc_return_shape_test.go:96-128`) does not hash `ReturnShape`, so verify `TestDocReturnShapePreservesExistingSurfaces` passes without drift (only regenerate `baseline.json` with `WS_REGEN_RETURN_SHAPE_BASELINE=1` if detail fields/text change).
3. **Test tightening & `ws/do` regression coverage:**
   - Tighten `agent_mail_routing_test.go:263`, `lead_mail_test.go:272`, and `session_mail_access_test.go:50` to assert exact JSON `"[]"` (rejecting `"null"`).
   - Update the two return-shape contract tests that currently assert `"null"` on empty `mailbox.recv`: `agents-plugin-tool/internal/mcp/return_shape_bound_test.go:108-115` (`returnShapeBoundMailboxHandlers`: once the root is plain `Envelope[]`, `returnShapeSamples.record` (`return_shape_maps_test.go:41-44`) rejects branch index >= 1, so record the empty sample as `recv(1, 0)` (or drop the index), assert `.([]any)` with `len == 0`, and rewrite the "empty mailbox must preserve null" message) and `agents-plugin-tool/internal/mcp/return_shape_struct_test.go:122-146` (`TestReturnShapeMailboxRecvEmptyAndPopulated`: flip both empty checks at lines 132 and 143 to a `[]any` type assertion plus `len == 0` check, and rewrite the doc comment at lines 122-124 that says recv "has always returned JSON null" and is not normalized).
   - Verified `doc_return_shape_test.go`, `tool_catalog_test.go:623`, `do_tool_test.go:65-90` (`TestDoAutoInjectJSONFormatParity`), `cmd/ws-toolgen/main_test.go`, `internal/mcp/toolgen/return_shape_test.go` (synthetic `| null` fixture only), and `cmd/ws-mcp/remote_mail_test.go:318` do not assert `"null"` for `mailbox.recv`.
   - Add a `ws/do` regression test in `agents-plugin-tool/internal/mcp/do_tool_test.go` using `doTestServer`, `runDo`, and `doValue` (`do_tool_test.go:28-63`) proving `ws.mailbox_recv()` on an empty inbox returns a real JS Array (`Array.isArray(res) === true && res.length === 0`) without throwing.
4. **Verification (host-neutral — configured remote `exec.lock_profiles` profile if available, else local `ws/exec.locked`):**
   - From `agents-plugin-tool/`:
     - `go test -race ./internal/mcp ./internal/wsdo ./internal/wsmailbox`
     - `go test ./internal/mcp -run '^TestDocReturnShapePreservesExistingSurfaces$'` (without `WS_REGEN_RETURN_SHAPE_BASELINE`, verifying zero drift)
     - `GOOS=windows go vet ./internal/mcp ./internal/wsdo ./internal/wsmailbox`

### Result (0ed488043b) - 2026-12-16

- `86d4c39ffc` made empty JSON receives return `[]` in `labelEnvelopes` and regenerated the catalog with an `Envelope[]` root. The TypeScript return type and baseline stayed unchanged. The Claude adapter comment now documents legacy `null` handling.
- `0ed488043b` tightened five existing tests and added `TestDoMailboxRecvEmptyArray`. It checks the JavaScript array and its length through the default `ws.mailbox_recv()` call.
- **T0 transparent.** Only the structured response uses this mapper (`mailbox_legend.go:64-68`, `mailbox_tools.go:357-362`). Text output, automatic claims (`lead_mail.go:383`) and stored mail are unchanged. The Claude parser accepts both wire forms (`watcher.ts:310-320`), confirmed with legacy, empty and populated inputs. No stored data needs recovery.
- Local `exec.locked` verification passed. The full `wsdo` and `wsmailbox` race suites passed on Go 1.26.2. After two MCP timeouts with Darwin ThreadSanitizer fork failures, the full MCP suite passed with `GOTOOLCHAIN=go1.23.12 go test -race -count=1 -timeout 40m -parallel 4 ./internal/mcp` (1627.036s). The sole failure at default parallelism on Go 1.23.12, `TestRationaleQueryDoBudgetCancelsLongScan`, also passed twice in isolation under the race detector.
- All 18 focused race tests passed, including catalog and TypeScript checks. The return-shape baseline passed without regeneration. Windows vet for all three packages, wait and Windows static guards, and `git diff --check` passed. Zero warnings. Independent correctness and performance reviews found no issues.
