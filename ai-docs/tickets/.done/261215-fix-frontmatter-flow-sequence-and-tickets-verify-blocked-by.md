---
title: "티켓 프론트매터 YAML flow 리스트 파싱 및 tickets.verify blocked-by 검증 추가"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 227d6d6627fd7937
sage-review-completeness-reviewed: 227d6d6627fd7937
completed: 2026-12-15
---

# Parse YAML Flow Sequences in Ticket Frontmatter and Validate blocked-by in tickets.verify

## Background

Two related gaps exist in ticket frontmatter parsing and verification under `agents-plugin-tool/internal/wsdoc/`:

1. **Flow sequences are misparsed as scalar strings in `frontmatterFromText` (`agents-plugin-tool/internal/wsdoc/frontmatter.go:19-73`).**
   Top-level `key: value` lines (`frontmatter.go:42-52`) call `cleanScalar(parts[1])` and only special-case `""`, `"[]"`, `"{}"`, `"null"`, and `"~"` to `map[string]string{}`; only indented `- item` lines (`frontmatter.go:56-61`) produce `[]string`. As a result, a single-line YAML flow sequence such as `blocked-by: [261214-feat-foo]`, `blocked-by: [a, b]`, `related: [261214-feat-foo]`, `plans: [a, b]`, or `assignee: [user@example.com]` is stored as a raw `string` (`"[261214-feat-foo]"`). Because `blockedByEntries` (`tickets_deps.go:39-75`), `relatedEntries` (`tickets.go:973-1007`), and `scalarList` (`tickets.go:1009-1027`) already accept `[]string`, fixing `frontmatterFromText` makes flow sequences work across all of them without changing their signatures — whereas today `blocked-by: [261214-feat-foo]` resolves to `"[261214-feat-foo]"` and fails `parseBlockedByEdge`.
2. **`verifyTicketFile` does not validate `blocked-by:` syntax (`agents-plugin-tool/internal/wsdoc/tickets_verify.go:128-211`).**
   `verifyTicketFile` checks `stem`, `status-dir`, `file-exists`, `frontmatter-fence`, `route-facts`, `ready-sage-posture`, `sage-review-freshness`, `close-date-field`, `unresolved-phases`, and `phase-result-heading`, while the cross-file graph pass (`tickets_graph.go:135-295`) checks only `parent:` and `related:`. Neither calls `blockedByEntries` + `parseBlockedByEdge`, so a malformed `blocked-by:` entry (an invalid stem, bad `#phaseN` suffix, or unclosed `[stem`) passes `tickets.verify` and `git.commit` silently and only fails later at `tickets.move(to: "ready")` (`blockedByPromotionError`, `tickets_deps.go:232-248`) or `tickets.query(ticket_stem: ...)` (`DispatchBlockForEnv`, `tickets_deps.go:201-223`).

## Decisions

1. **Parse single-line YAML flow sequences (`[...]`) in `frontmatterFromText` (`agents-plugin-tool/internal/wsdoc/frontmatter.go:42-52`).**
   - Inspect raw trimmed `parts[1]` **before** calling `cleanScalar(parts[1])` so quoted scalars whose contents start and end with brackets (e.g., `title: "[literal]"` or `title: '[literal]'`) begin with `"` or `'`, not `[`, and stay literal `string` values through `cleanScalar`.
   - Add a small quote-aware single-line scanner `parseFlowSequence(raw string) ([]string, bool)`:
     - Trims outer whitespace; returns `nil, false` unless the trimmed value starts with `'['`.
     - Scans until the matching unquoted `']'`, tracking `"..."` (`\"`, `\\` escapes) and `'...'` (`''` YAML escape) so commas, `#`, or brackets inside quoted elements (e.g., `["a, b", 'c [d]', "e#1"]`) do not split items or close the sequence early.
     - Returns `nil, false` on unquoted nested `'['` (`[[a]]`, `[a, [b]]`) or an unclosed `'['` reaching end of line (`[stem`).
     - After the matching outer `']'`, allows only empty trailing whitespace or a whitespace-preceded `# comment` (matching `inlineCommentIndex`, `frontmatter.go:129-136`); any non-comment trailing token (`[WIP] foo`) returns `nil, false` and falls through to `cleanScalar(parts[1])` so scalar strings containing brackets remain scalars.
     - Splits top-level unquoted commas, applies `cleanScalar` to each element (stripping quotes and any trailing inline comments while keeping `<stem>#<phaseN>` intact because `#` has no preceding space), and drops empty elements (e.g., `[   ]`, trailing comma `[a, ]`).
   - Preserve empty-sequence compatibility: when `parseFlowSequence` succeeds with `len(items) == 0` (e.g., `[]` or `[   ]`), store `map[string]string{}` just like existing `frontmatter.go:46-47` (`blockedByEntries`, `relatedEntries`, `scalarList`, and string assertions already treat `map[string]string{}` as empty/absent). When `len(items) > 0`, store `items` (`[]string`).
   - Leave `blockedByEntries`, `relatedEntries`, and `scalarList` (`plans`, `skeletons`, `assignee`) signatures unchanged; they already normalize `[]string`.
   - **(4171) Key-agnostic detection:** `parseFlowSequence` applies to every top-level key, matching the existing key-agnostic block-sequence (`- item`) handling at `frontmatter.go:56-61`. An unquoted `parent: [stem]`, `title: [Draft]`, or `sage-review-design: [x]` therefore becomes `[]string`, and string-only readers (`.(string)` assertions such as `parent` at `tickets.go:527`, `effectiveSageReviewPostures`, and `TicketInfo` title) see it as absent, exactly as they already do for a block-sequence value on those keys. Quoted scalars (`title: "[Draft]"`) and bracketed text with trailing words (`[WIP] title`) stay strings. No existing ticket uses an unquoted bracket-only value on a string key. A `frontmatter_test.go` case pins this behavior.
     - *Rejected:* Restricting flow-sequence conversion to a hardcoded list-key allowlist (`blocked-by`, `related`, `plans`, `skeletons`, `assignee`). It couples the generic parser to the ticket schema and diverges from block-sequence handling.
   - **(4173) Element cleaning:** `parseFlowSequence` applies `cleanScalar` to each element. `blockedByEntries` (`tickets_deps.go:44`) and `relatedEntries` apply `cleanScalar` again to each `[]string` item, so a quoted element containing a whitespace-preceded `#` (e.g. `["a #b"]`) is cut to `a` by that second pass. This is accepted because ticket stems and `#phaseN` suffixes never contain ` #`. A `frontmatter_test.go` / `readTicketFromBytes` case pins the resulting value so any later change is deliberate.
     - *Rejected:* Changing `blockedByEntries` / `relatedEntries` to skip `cleanScalar` for `[]string` items. Block-sequence items still rely on that pass, and the case is unreachable for valid stems.
   - *Rejected:* Checking `[...]` after `cleanScalar(parts[1])` (would strip surrounding quotes from `"[literal]"` and misparse it as `[]string{"literal"}`); naive `strings.Split(..., ",")` (breaks quoted commas/brackets and nested/unclosed detection); adding a full YAML parser dependency for single-line frontmatter flow lists.

2. **Validate `blocked-by:` entries inside `verifyTicketFile` (`agents-plugin-tool/internal/wsdoc/tickets_verify.go:128-211`).**
   - Parse `fm := frontmatterFromText(text)` once in `verifyTicketFile` from the `text` already read at `tickets_verify.go:148-153` (replacing the duplicate `frontmatter(absPath)` disk reads at lines 170 and 199).
   - For every ticket file (across `idea`, `todo`, `ready`, `.done`, `.dropped`), validate every entry from `blockedByEntries(fm["blocked-by"])`:
     ```go
     for _, spec := range blockedByEntries(fm["blocked-by"]) {
         if _, ok := parseBlockedByEdge(spec); !ok {
             addFinding("blocked-by", fmt.Sprintf("malformed blocked-by entry %q; expected <stem> or <stem>#<phaseN>", spec))
         }
     }
     ```
   - Guardrail name `"blocked-by"` follows `verifyTicketFile`'s kebab-case guardrail identifiers (`"frontmatter-fence"`, `"close-date-field"`, `"ready-sage-posture"`, `"phase-result-heading"`), and the message format matches `DispatchBlockForEnv` (`tickets_deps.go:214`) and `blockedByPromotionError` (`tickets_deps.go:237`).
   - Empty `blocked-by:` / `blocked-by: []` yields `nil` from `blockedByEntries` and produces no finding. Valid scalar, block-sequence (`- item`), flow-sequence (`[stem]`, `[a, b#phase1]`), and `<stem>` / `<stem>#<N>` / `<stem>#phase<N>` entries pass cleanly. Invalid stems, bad `#phase` suffixes (`#0`, `#-1`, `#x`), nested brackets (`[[stem]]`), and unclosed flow brackets (`[stem` -> scalar `"[stem"` -> invalid stem) all emit a hard `VerifyFinding`, blocking both `tickets.verify` and `git.commit` (`verifyAdapterEnv`, `internal/mcp/server_tickets.go:153-182`).
   - Board audit on 2026-12-15 across all `ai-docs/tickets/` status directories (`idea/`, `todo/`, `ready/`, `.done/`, `.dropped/`) confirmed 120 existing `blocked-by:` entries across 101 files (28 in open directories — 20 in `todo/`, 8 in `ready/`, 0 in `idea/` — plus 86 in `.done/` and 6 in `.dropped/`, all valid `<stem>` or `<stem>#<phaseN>`), 0 invalid `blocked-by:` entries, and 0 non-empty flow sequences (2 `.dropped/` tickets use `related: []`: `ai-docs/tickets/.dropped/260404-research-marathon-skill-improvements.md`, `ai-docs/tickets/.dropped/260410-refactor-enter-session-briefing-detail.md`), so no existing ticket fails this guardrail.
   - *Rejected:* Putting `blocked-by:` checks only in `tickets_graph.go` (`tickets_graph.go` produces non-blocking `VerifyAdvisory` outputs for cross-file checks where a stem may live on an unmerged branch; malformed `blocked-by` syntax is an intra-file defect that belongs in `verifyTicketFile` as a hard `VerifyFinding`).

## Compatibility

- **Tier: T0 transparent** (`ai-docs/manuals/release-compatibility.md`).
- **Wire & store surface:** No MCP tool name, argument schema, `/mcp` hello, `TicketInfo` JSON field (`TicketInfo.BlockedBy` at `tickets.go:131` remains `[]string`), or persistent store format changes.
- **Forward (existing tickets -> new binary):** All existing tickets in `ai-docs/tickets/` use scalars, block sequences, or `[]`, and quoted `"[literal]"` scalars remain strings because flow-sequence detection runs before `cleanScalar`. Every existing `blocked-by:` entry passes `parseBlockedByEdge`.
- **Backward (new tickets -> older pre-fix binary):** An older pre-fix binary lacks `parseFlowSequence` (`frontmatter.go:45-50` treats `[stem]` as scalar `"[stem]"`) and lacks the `verifyTicketFile` `"blocked-by"` guardrail (`tickets_verify.go:128-211`). Ticket authors who need compatibility with older pre-fix binaries reading new tickets should still prefer scalar (`blocked-by: stem`) or block-sequence (`- stem`) syntax, while the new parser accepts standard single-line YAML flow sequences cleanly.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **No extra disk reads (`ai-docs/manuals/performance.md`):** Reuse the already-read `text` buffer in `verifyTicketFile` via `frontmatterFromText(text)` rather than calling `frontmatter(absPath)` multiple times.
- **Unified wait criteria & CI parity (`ai-docs/manuals/testing.md`):** Any new or edited Go tests must use `t.TempDir()` cleanly without raw timers/sleeps and keep `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green.
- **Host-neutral verification (`(3909)=a`):** Never hardcode machine-local `exec.lock_profiles` names in code, tests, tickets, or verification commands; run narrow `go test` / `go vet` commands directly or via `ws/exec.locked` without a machine-specific `profile`.

## Prior Art

- `agents-plugin-tool/internal/wsdoc/frontmatter.go:16-136` (`frontmatterFromText`, `cleanScalar`, `inlineCommentIndex`)
- `agents-plugin-tool/internal/wsdoc/frontmatter_test.go:5-65`
- `agents-plugin-tool/internal/wsdoc/tickets.go:640-667, 973-1027` (`readTicketFromBytes`, `relatedEntries`, `scalarList`)
- `agents-plugin-tool/internal/wsdoc/tickets_deps.go:39-104, 201-248` (`blockedByEntries`, `parseBlockedByEdge`, `DispatchBlockForEnv`, `blockedByPromotionError`)
- `agents-plugin-tool/internal/wsdoc/tickets_deps_test.go:13-65`
- `agents-plugin-tool/internal/wsdoc/tickets_verify.go:128-211` (`verifyTicketFile`, `VerifyFinding`)
- `agents-plugin-tool/internal/wsdoc/tickets_verify_test.go:1-669`
- `agents-plugin-tool/internal/wsdoc/tickets_graph.go:9-17, 235-295`
- `agents-plugin-tool/internal/mcp/server_tickets.go:153-218` (`verifyAdapterEnv`, `formatTicketVerify`)
- `agents-plugin-tool/internal/mcp/tickets_verify_test.go:14-102`
- `agents-plugin-tool/internal/mcp/ticket_dispatch_gate_test.go:16-118`

## Prior Decisions

- 260913-feat-promotion-dependency-landing-gate (2026-09-13, commit): "260913-feat-promotion-dependency-landing-gate (both phases): typed optional blocked-by: frontmatter edge; live dispatch_blocked on tickets.query point-resolve; tickets.move(to:ready)..." — bearing: supports
- 2383bddfcc7d (2026-09-13, commit): "blocked-by is a separate typed key from soft related: so the machine signal needs no prose parsing; the hard gate fires only on an explicit edge, preserving today's behavior (graceful degradation)..." — bearing: constrains
- 261214-chore-mcp-schema-diet-tickets-review-agents (2026-12-14, commit): "T0 compatibility: validation behavior change only; VerifyResult schema, VerifyFinding fields, and MCP tool signatures/schemas remain identical." — bearing: constrains
- 260720-wsdoc-commit-boundary (2026-11-10, commit): "wsexec is a new leaf package because wsdoc may not import wsgit (the {#260720-wsdoc-commit-boundary} rule) and wsstate sits below wsgit; one copy of the lookup beats two more." — bearing: constrains
- 260909-refactor-retire-spec-mental-model-layers (2026-09-10, commit): "The category-exemption map was named for the gate that just died, and its surviving caller is the route-facts tip, so it is renamed to nonImplementationCategories..." — bearing: supports
- 260503-feat-agents-plugin-runtime-boundary (2026-05-03, commit): "User chose Go for the MCP runtime because company Windows deployment should not depend on Python, Node, Cargo, or Visual Studio Build Tools on target machines." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | edits agents-plugin-tool/internal/wsdoc/frontmatter.go, frontmatter_test.go, tickets_verify.go, tickets_verify_test.go, and internal/mcp parity tests |
| scope.surface | internal | parseFlowSequence and verifyTicketFile are unexported in internal/wsdoc; exported TicketVerify, VerifyResult, and TicketInfo APIs stay unchanged |
| scope.new_public_symbol | no | only unexported parseFlowSequence helper added in agents-plugin-tool/internal/wsdoc/frontmatter.go |
| scope.new_type_contract | no | existing BlockedBy []string, VerifyResult, VerifyFinding, and DispatchBlock contracts unchanged |
| scope.test_surface | existing | extends agents-plugin-tool/internal/wsdoc/frontmatter_test.go, tickets_verify_test.go, internal/mcp/tickets_verify_test.go, and ticket_dispatch_gate_test.go |
| complexity.reuse_points | confirmed | reuses cleanScalar, inlineCommentIndex, blockedByEntries, parseBlockedByEdge, and addFinding |
| complexity.side_effect_risk | moderate | frontmatterFromText feeds all wsdoc ticket readers and verifyTicketFile gates git.commit via verifyAdapterEnv |
| risk.correctness | moderate | quote, escape, comment, and nested-bracket edge cases in parseFlowSequence risk misclassifying quoted or "[WIP] title" scalars if mis-ordered |
| risk.fit | low | aligns with frontmatterFromText, blockedByEntries, and verifyTicketFile kebab-case guardrails without external YAML dependencies |
| risk.test | moderate | adds frontmatter unit cases, TicketVerify blocked-by cases, and MCP tickets.verify/git.commit/tickets.query parity tests |
| risk.security_or_contract | moderate | verifyTicketFile blocks git.commit on malformed blocked-by across all status dirs; 0 regressions across all 120 existing entries |

## Phases

### Phase 1: Parse Single-Line Flow Sequences in `frontmatterFromText` and Validate `blocked-by` in `verifyTicketFile`

#### Goals
1. **Flow-sequence parsing (`agents-plugin-tool/internal/wsdoc/frontmatter.go`):**
   - Implement `parseFlowSequence(raw string) ([]string, bool)` and call it in `frontmatterFromText` on top-level `key: value` lines before `cleanScalar(parts[1])`.
   - Support single-item (`[stem]`), multi-item (`[a, b]`), whitespace-padded (`[ a , b ]`), quoted-item (`["a, b", 'c [d]']`), and trailing-comment (`[a, b] # note`) flow sequences, storing non-empty results as `[]string` and empty sequences (`[]`, `[   ]`) as `map[string]string{}` (matching current `[]` behavior).
   - Keep quoted bracketed scalars (`title: "[not-a-list]"`, `title: '[not-a-list]'`), unclosed brackets (`[stem`), nested brackets (`[[a]]`, `[a, [b]]`), and brackets with trailing non-comment text (`[WIP] title`) as scalars via `cleanScalar(parts[1])`.
2. **Intra-file `blocked-by` verification (`agents-plugin-tool/internal/wsdoc/tickets_verify.go`):**
   - Parse `fm := frontmatterFromText(text)` once in `verifyTicketFile` (eliminating redundant `frontmatter(absPath)` calls) and validate each entry from `blockedByEntries(fm["blocked-by"])` with `parseBlockedByEdge(spec)`.
   - Emit `addFinding("blocked-by", fmt.Sprintf("malformed blocked-by entry %q; expected <stem> or <stem>#<phaseN>", spec))` for any invalid entry (invalid stem, invalid `#phaseN` suffix, unclosed `[stem`, nested bracket), so `tickets.verify` and `git.commit` reject malformed `blocked-by:` identically before `tickets.move` or `tickets.query`.
3. **Tests (`frontmatter_test.go`, `tickets_verify_test.go`, and MCP `tickets_verify_test.go` / `ticket_dispatch_gate_test.go`):**
   - `frontmatter_test.go`: test single-item `[stem]`, multi-item `[a, b]`, whitespace padding, quoted items `["a", 'b']` and `["a, b", 'c#1']`, trailing comment `[a, b] # note`, empty `[]` / `[   ]` preserving `map[string]string{}`, quoted literal `"[not-a-list]"` and `'[not-a-list]'` remaining `string`, `[WIP] title` remaining `string`, unclosed `[stem` and nested `[[a]]` remaining `string`, and `readTicketFromBytes` end-to-end extraction of `BlockedBy`, `Related`, `Plans`, and `Assignee` from flow sequences.
   - `tickets_verify_test.go`: test `TicketVerify` accepting valid scalar, block-sequence (`- item`), and flow-sequence (`[stem]`, `[a, b#phase2]`) `blocked-by:` entries as well as empty `blocked-by:` / `blocked-by: []`; test `TicketVerify` emitting hard `"blocked-by"` `VerifyFinding`s for invalid stems (`not-a-stem`), invalid `#phase` suffixes (`260101-feat-a#0`, `260101-feat-a#-1`, `260101-feat-a#x`), unclosed flow sequences (`[260101-feat-a`), and nested brackets (`[[260101-feat-a]]`).
   - `internal/mcp` parity test (`tickets_verify_test.go` / `ticket_dispatch_gate_test.go`), named with the `TestTicketsVerify` / `TestTicketsQuery…Dispatch` prefixes so the Verification `-run` filter selects them (e.g. extend `TestTicketsVerifyGitCommitCallSiteParity*` and `TestTicketsQueryPointResolveDispatch*`): verify MCP `tickets.verify` and `git.commit` reject malformed `blocked-by:` identically while valid flow-sequence `blocked-by: [260101-feat-prereq]` passes `tickets.verify` and triggers `dispatch_blocked` cleanly in `tickets.query`.

#### Verification
From `agents-plugin-tool/` (host-neutral; run directly or inside `ws/exec.locked` without machine-specific `profile`):
- `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsdoc`
- `env -u WS_MCP_NAMESPACE go test -race -count=1 -run 'TestTicketsVerify|TestTicketsQuery.*Dispatch' ./internal/mcp`
- `env -u WS_MCP_NAMESPACE go test -count=1 -short ./internal/wstestutil` (confirms `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` stay green)
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./internal/wsdoc ./internal/mcp`
- Confirm `ws/tickets.verify` passes across existing `ai-docs/tickets/` entries with zero regressions.

### Result (4247fcf) - 2026-12-15

- **Landed:** `6c21337` adds unexported `parseFlowSequence` in `agents-plugin-tool/internal/wsdoc/frontmatter.go` and calls it on the raw top-level value before `cleanScalar` (key-agnostic; empty → `map[string]string{}`, non-empty → `[]string`; quoted `"[x]"`, `[WIP] title`, unclosed and nested brackets stay scalars), with `TestParseFlowSequence`, `TestFrontmatterFlowSequences` (Decision 4171/4173 pins), and `TestReadTicketFromBytesFlowSequences`. `4247fcf` parses `fm := frontmatterFromText(text)` once in `verifyTicketFile` (dropping both `frontmatter(absPath)` re-reads) and emits hard `"blocked-by"` findings for entries rejected by `parseBlockedByEdge` across all status dirs, with `TestTicketVerifyBlockedByValidation`, MCP `TestTicketsVerifyGitCommitCallSiteParityBlocksMalformedBlockedBy`, and `TestTicketsQueryPointResolveDispatchFlowSequenceBlockedBy`.
- **Verification (from `agents-plugin-tool/`):** `go test -race -count=1 ./internal/wsdoc` ok; `go test -race -count=1 -run 'TestTicketsVerify|TestTicketsQuery.*Dispatch' ./internal/mcp` ok; `go test -count=1 -short ./internal/wstestutil` ok (ratchet + Windows static guards); `GOOS=windows go vet ./internal/wsdoc ./internal/mcp` clean. Board audit with the new code (`TicketVerifyEnv` over all 2052 tickets in idea/todo/ready/.done/.dropped, temporary uncommitted harness): 0 `blocked-by` findings; the remaining pre-existing findings (close-date-field 200, phase-result-heading 91, frontmatter-fence 1, all on legacy tickets) come from unchanged guardrails.
- **Review (lite):** code-review-lite clean with 1 Minor (unquoted whitespace-preceded `#` inside `[...]`, e.g. `[a # c]`, is not treated as a comment; unreachable for valid stems, left as-is); code-review-performance clean.
