---
title: "@returnsGo 3개 도구(tickets.verify·git.merge·companion.recall_memory) snake_case JSON 태그 통일 및 정적 가드 추가"
related:
  261214-feat-sessions-sqlite-store-and-retire-non-daemon-mcp: "Sibling track/0.56 T3 ticket sharing the 0.56.0 minor-boundary cutover; coordinate minor version bump (0.55.x -> 0.56.0) across cmd/ws-mcp and agents-plugin-wsflow."
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1b2c47b56241b68d
sage-review-completeness-reviewed: 1b2c47b56241b68d
completed: 2026-12-15
---

# Unify `@returnsGo` PascalCase JSON Tags to `snake_case` (`tickets.verify`, `git.merge`, `companion.recall_memory`) and Add Static Guard (T3)

## Background

Across the 92 tools carrying `ReturnShape` metadata in `agents-plugin-tool/internal/mcp/tools_generated.go` (64 `@returnsGo` and 28 `@returnShape` declarations under `agents-plugin-tool/internal/mcp/toolsot/*.d.ts`), 3 `@returnsGo`-bound Go return types omit `json:` struct tags and therefore emit PascalCase JSON keys through `encoding/json` and `ws/doc` `ReturnShape`:

1. **`tickets.verify`** (`agents-plugin-tool/internal/mcp/toolsot/11_tickets_review_path.d.ts:411`, `@returnsGo wsdoc.VerifyResult`): `VerifyResult` (`OK`, `Findings`, `Warnings`, `Advisories`), `VerifyFinding` (`Path`, `Guardrail`, `Message`), and `VerifyAdvisory` (`Kind`, `Text`) in `agents-plugin-tool/internal/wsdoc/tickets_verify.go:13-54` have no `json:` tags. `handleTicketsVerify` (`agents-plugin-tool/internal/mcp/server_dispatch_tickets_playbook.go:503-505`) marshals `VerifyResult` via `toolJSONResponse`, producing `ReturnShape` keys `OK`, `Findings`, `Warnings`, `Advisories`, `Kind`, `Text`, `Path`, `Guardrail`, `Message` (`tools_generated.go:1193`). These structs are in-memory only and are never written to disk.
2. **`git.merge`** (`agents-plugin-tool/internal/mcp/toolsot/05_git_worktree.d.ts:267`, `@returnsGo mcp.implMergeResult`): `implMergeResult` and `implMergeReviewEvidence` (`agents-plugin-tool/internal/mcp/git_merge.go:35-55`) already tag all fields in `snake_case` except `implMergeReviewEvidence.Frontier *wsreview.Entry` (`git_merge.go:36`). `wsreview.Entry` (`agents-plugin-tool/internal/wsreview/ledger.go:28-33`: `Base`, `Head`, `Verdict`, `Ref`) has no `json:` tags, producing nested `ReturnShape` type `Entry = { Base: string; Head: string; Verdict: string; Ref: string; }` (`tools_generated.go:1144`). Inspection confirms `wsreview.Entry` is **not** an on-disk JSON/JSONL schema: `ai-docs/.review-ledger.md` is a plain line-oriented text file (`<base>..<head>: <verdict>[ -> <ref>]`, parsed and formatted via `entryLineRE`, `ParseEntries`, `ParseLatest`, `ParseFrontier`, and `formatEntry` at `wsreview/ledger.go:97,108-200,335-340`). Meanwhile, sibling JSON frontier surfaces already emit lowercase keys: `review.marker` uses `reviewMarkerJSON` / `reviewClaimJSON` (`agents-plugin-tool/internal/mcp/server_git.go:299-332`), and dashboard `GET /s/<reply-id>/review-ledger` (`agents-plugin-tool/internal/wsdashboard/reviewledger.go:17,31`, `agents-plugin-tool/internal/wsdashboard/page_routes.go:449`) serializes `wsreview.CheckpointStatus`, whose `Frontier` uses `wsreview.CheckpointFrontier` (`agents-plugin-tool/internal/wsreview/checkpoint_status.go:27-32`, already tagged `json:"base"`, `json:"head"`, `json:"verdict"`, `json:"ref"`).
3. **`companion.recall_memory`** (`agents-plugin-tool/internal/mcp/toolsot/14_companion.d.ts:326`, `@returnsGo wsdashboard.CompanionRecallResult`): `CompanionRecallResult` (`agents-plugin-tool/internal/wsdashboard/companion_act.go:77-83`) tags its top-level fields in `snake_case` (`soul_id`, `scope`, `project_key`, `query`, `snippets`), whereas nested `CompanionRecallSnippet` (`agents-plugin-tool/internal/wsdashboard/companion_soul_prompt.go:20-25`: `Source`, `Timestamp`, `Content`, `Tags`) has no `json:` tags, producing `CompanionRecallSnippet = { Source: string; Timestamp: string; Content: string; Tags: string[] | null; }` (`tools_generated.go:1217`). `CompanionRecallSnippet` is an in-memory projection built by `soulEntriesToRecallSnippets` / `episodesToRecallSnippets` (`companion_act.go:543-577`) and `defaultWakeRecall` (`companion_soul_prompt.go:627-666`); it is never persisted to SQLite or files (persistent Soul shards serialize `SoulShardEntry` in `companion_soul.go:46-53`, and persistent episodes serialize `CompanionEpisode` in `companion_episodes.go:43-50`).

Because `cmd/ws-toolgen` (`agents-plugin-tool/internal/mcp/toolgen/return_fields.go:157-163`) silently falls back to Go exported field names when a `json:` tag is absent, future `@returnsGo` structs can introduce new untagged PascalCase or non-`snake_case` wire fields without failing any catalog or contract test.

## Decisions

- **(4174)=a (Owner-Confirmed) — Unify all 3 untagged PascalCase `@returnsGo` types to `snake_case` on `track/0.56` (T3) and add a static guard:**
  - Target **`track/0.56`** with an owner-approved **T3 old-version boundary** (`ai-docs/manuals/release-compatibility.md`); keep `develop` (`0.55.x`) untouched.
  - Add explicit `json:"snake_case"` tags to all 3 untagged `@returnsGo` return types (`wsdoc.VerifyResult` / `VerifyFinding` / `VerifyAdvisory`, `wsreview.Entry`, and `wsdashboard.CompanionRecallSnippet`), regenerate `agents-plugin-tool/internal/mcp/tools_generated.go` via `ws-toolgen`, and add a static test guard preventing future exported struct fields in `@returnsGo` / `ReturnShape` declarations from omitting `json:` tags or using non-`snake_case` JSON keys.
- **Exact JSON tag contract for the 3 return types (preserving existing nullability/presence, changing key casing only):**
  - `agents-plugin-tool/internal/wsdoc/tickets_verify.go`:
    ```go
    type VerifyFinding struct {
    	Path      string `json:"path"`
    	Guardrail string `json:"guardrail"`
    	Message   string `json:"message"`
    }

    type VerifyAdvisory struct {
    	Kind string `json:"kind"`
    	Text string `json:"text"`
    }

    type VerifyResult struct {
    	OK         bool             `json:"ok"`
    	Findings   []VerifyFinding  `json:"findings"`
    	Warnings   []VerifyFinding  `json:"warnings"`
    	Advisories []VerifyAdvisory `json:"advisories"`
    }
    ```
  - `agents-plugin-tool/internal/wsreview/ledger.go`:
    ```go
    type Entry struct {
    	Base    string `json:"base"`
    	Head    string `json:"head"`
    	Verdict string `json:"verdict"`
    	Ref     string `json:"ref"`
    }
    ```
    (`json:"ref"` without `omitempty` matches `wsreview.CheckpointFrontier` at `wsreview/checkpoint_status.go:27-32` and preserves `Entry`'s non-optional `ref: string` presence in `ReturnShape`.)
  - `agents-plugin-tool/internal/wsdashboard/companion_soul_prompt.go`:
    ```go
    type CompanionRecallSnippet struct {
    	Source    string   `json:"source"`
    	Timestamp string   `json:"timestamp"`
    	Content   string   `json:"content"`
    	Tags      []string `json:"tags"`
    }
    ```
- **Static guard placement, checks, and frozen legacy exemptions:**
  - Place the guard in `agents-plugin-tool/internal/mcp/` (alongside `doc_return_shape_test.go` / `return_shape_struct_test.go`, rather than failing `cmd/ws-toolgen` on its synthetic `toolgen/testdata/return-shapes/internal/shapes/types.go` dominance fixtures) so `go test ./internal/mcp/...` validates live production `@returnsGo` sources and generated `ReturnShape` entries:
    1. **Explicit `json:` tag check across `@returnsGo` Go types:** Parse `toolsot/*.d.ts` for `@returnsGo` bindings and inspect every reachable Go struct type in `internal/*` (matching `toolgen`'s AST discovery across non-test `.go` files). Every exported struct field emitted to JSON (excluding `json:"-"` and anonymous embedded structs that do not specify a JSON field name) MUST carry a non-empty explicit `json:"<name>..."` tag (failing on missing tags or empty-name options such as `json:",omitempty"`).
       - **(4360) Reuse `toolgen`'s traversal rather than a parallel walker:** Export a narrow helper from `internal/mcp/toolgen` (e.g. one that lists, per `@returnsGo` binding, the reachable JSON-emitted struct fields with their tag status) built on the existing `shapeExtractor` (`toolgen/return_fields.go`, `return_shape.go`), and call it from the `internal/mcp` guard test. Reuse over re-implementation: the walker must apply exactly `toolgen`'s boundaries — no struct expansion for types with `MarshalJSON`/`MarshalText` (`return_shape.go:322-325`, `return_marshal.go`), `time.Time` / `json.RawMessage` special cases, and the stop at non-`<module>/internal/` packages (`return_shape.go:96-105,424`) — or it reports false positives on fields `encoding/json` never emits. Check 1 overlaps check 2 (an untagged or `json:",omitempty"` field already surfaces as a PascalCase key); its distinct value is explicit-tag hygiene, so keep it but keep it thin.
    2. **`snake_case` key check across all `ReturnShape` surfaces (`@returnsGo` and `@returnShape`):** Inspect every object field name in `generatedToolCatalogEntries()` `ReturnShape` and require `^[a-z][a-z0-9_]*$` unless `(tool, key)` is present in a frozen, shrinking-only legacy camelCase allowlist. Zero PascalCase keys may be exempted.
       - **(4362) Also cover `CatalogReturn` when non-empty:** Apply the same `snake_case` rule and the same allowlist to each catalog entry's `CatalogReturn` whenever it is non-empty (no entry has one on this branch today; the schema-diet children `(70)`/`(76)` plan raw-TS `@catalogReturn`), so the guard cannot be bypassed once those land on `track/0.56`.
  - **Frozen legacy camelCase allowlist (verified against `tools_generated.go`):** Only these existing camelCase fields (backed by already-shipped/persisted schemas) are exempted, and no new entry may ever be added:
    - `tracker.query` (`toolsot/08_board_tracker.d.ts` `@returnShape`, backed by `wstrackerhost.StoreView` camelCase keys: `syncedAt`, `wikiWarnings`, `isMember`, `rolesProblems`, `bodyRev`, `priorityLevel`, `priorityName`, `canUnhide`, `lastActivity`, `ccSources`, `orgCC`, `ccExcluded`, `itemOrder`, `noteBy`, `ruleLevels`, `ruleRequest`, `handoffOf`, `handoffFrom`, `handoffNote`, `answerNote`, `leadAtAccept`, `statusOrigin`, `statusBy`, `lastUpdate`, `assignRoot`, `includeRoot`, `otherMember`, `parentThread`, `ccNotices`)
    - `companion.act` (`wsdashboard.CompanionPhoneMessage` at `companion_phone.go:78-79`: `createdAt`, `confirmCard`)
    - `companion.remember_soul` (`wsdashboard.RememberSoulResult` at `companion_memory.go:152-158`, embedding `CompanionEpisode` and `SoulPendingItem` at `companion_episodes.go:45-46,88,94`: `projectKey`, `createdAt`, `soulId`; `SoulShardEntry` at `companion_soul.go:46-53` already uses lowercase/`snake_case` tags)
    - `companion.remember_episode` (`wsdashboard.CompanionEpisode` at `companion_episodes.go:45-46`: `projectKey`, `createdAt`)

### Compatibility Tier: T3 (Old-Version Boundary, Owner-Approved `(4174)=a`)

- **Wire-surface tier:** Changing `tickets.verify`, `git.merge` (`review.frontier`), and `companion.recall_memory` (`snippets[]`) JSON keys from PascalCase (`OK`, `Findings`, `Warnings`, `Advisories`, `Kind`, `Text`, `Path`, `Guardrail`, `Message`, `Base`, `Head`, `Verdict`, `Ref`, `Source`, `Timestamp`, `Content`, `Tags`) to `snake_case` changes `tools/call` (`format: "json"` / `ws/do`) responses (`mcp/server_dispatch_tickets_playbook.go:503-505`, `mcp/git_merge.go:36`, `mcp/companion_tools.go:440`) and `ws/doc` `ReturnShape` strings (`mcp/tools_generated.go:1144,1193,1217`, `mcp/doc_tool.go:219-220,397-405`). A `0.55.x` caller parsing PascalCase keys against a `0.56` daemon, or a `0.56` caller parsing `snake_case` keys against a `0.55.x` daemon, will miss those fields without a minor boundary.
- **On-disk / store compatibility (no stored format changes):**
  - `wsreview.Entry` is in-memory only; `ai-docs/.review-ledger.md` uses plain line-oriented text (`wsreview/ledger.go:97,108-200,335-340`), and dashboard `/api/git/review-ledger` uses `wsreview.CheckpointFrontier` (`wsreview/checkpoint_status.go:27-32`, already lowercase `json:` tagged).
  - `wsdoc.VerifyResult`, `VerifyFinding`, `VerifyAdvisory` (`wsdoc/tickets_verify.go:13-54`) and `wsdashboard.CompanionRecallSnippet` (`wsdashboard/companion_soul_prompt.go:20-25`) are pure in-memory response types never persisted to disk.
- **Boundary enforcement on `track/0.56` (`ai-docs/manuals/release-compatibility.md`):**
  - `/mcp` hello enforces `SameMinor` (`wsdashboard/proxy.go:268-292`) and rejects mismatched-minor sessions before dispatch;
  - `agents-plugin-wsflow/bin/ws-mcp-launcher.py:1010-1016,2419-2421` (`DaemonNewerMinor`) fails previous-minor plugin sessions with the update-and-restart error when a `0.56` daemon runs;
  - `wsdashboard/minor_floor.go:148-202`, `wsdashboard/daemon_start.go:87-91,549-553`, `wsdashboard/ensure.go:229-231,265-269`, and Electron LKG (`desktop/electron/lkg.cjs:116-153`, `daemon-connect.cjs:180-194`) enforce `daemon-minor-floor` (`0.56`);
  - `cmd/ws-mcp/main.go:19` (`version`) and `agents-plugin-wsflow` manifests (`runtime.json`, `.claude-plugin/plugin.json`, `.codex-plugin/plugin.json`, embedded via `scripts/generate-package-assets.py`) carry the `0.56` minor bump on `track/0.56`.
  - **(4361) The `0.56` version bump is out of scope for this ticket:** Sibling `261214-feat-sessions-sqlite-store-and-retire-non-daemon-mcp` (`ready/`) owns the bump in its own Phase 1 (`cmd/ws-mcp/main.go:19` `0.55.8-dev` -> `0.56.0-dev`, `runtime.json` constraints, plugin manifests, generated package assets). Do not edit version files here, whichever ticket lands first; this avoids a partial or conflicting bump of `runtime.json` and package assets. The T3 wire change remains safe because `track/0.56` cannot ship without the sibling's boundary.

### Rejected Alternatives (`(4174)`)

1. **`(4174)` Option B (`tickets.verify` only):** Leaves `git.merge` (`wsreview.Entry`) and `companion.recall_memory` (`CompanionRecallSnippet`) as untagged PascalCase exceptions on `0.56`.
2. **`(4174)` Option C (`develop` T0 dual-key wrapper):** Emitting duplicate PascalCase + `snake_case` keys bloats wire/catalog shapes, violates single-shape `ReturnShape` contracts, and keeps legacy PascalCase keys alive.
3. **`(4174)` Option D (keep PascalCase + catalog-only):** Retains inconsistent PascalCase keys alongside `snake_case` siblings (`review.marker`, `git.commit`, `CompanionRecallResult`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Target branch / merge destination:** **`track/0.56`**. Isolate this T3 change on `track/0.56`; do NOT merge into `develop` (`0.55.x` remains untouched per `AGENTS.md` `### Branch Policy`).
- **Callers & test surfaces verified in this `track/0.56` checkout:**
  - `agents-plugin-tool/internal/mcp/tools_generated.go:1144,1193,1217` must be regenerated with `go generate ./internal/mcp` (`ws-toolgen -in toolsot -out tools_generated.go`).
  - `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json` (`doc_return_shape_test.go:96-128`) strips `returns` and `\n\nReturns` before hashing, and `testdata/tools_golden.json` (`tool_golden_test.go`) pins wire input schemas/descriptions without `ReturnShape`; neither fixture should change unless unrelated fields change.
  - Existing `ReturnShape` contract tests (`internal/mcp/return_shape_struct_test.go:36,48,58`, `return_shape_bound_test.go:85`, `return_shape_git_worktree_test.go:74-78`, `return_shape_bound_hosts_test.go:68`) automatically validate marshaled JSON against the regenerated `ReturnShape`.
  - Existing Go struct-decoding callers (`internal/mcp/commit_provenance_test.go:110,542`, `git_merge_lease_release_test.go:31`, `hosted_env_paths_test.go:191` decoding `implMergeResult`) remain compatible once `wsreview.Entry` carries `json:"base"`/`"head"`/`"verdict"`/`"ref"`.
  - Repository-wide scan across `agents-plugin-wsflow/`, `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, and `agents-plugin-tool/` (`*.go`) confirmed zero playbooks, skills, JS/TS assets, or Go tests assert raw PascalCase JSON keys from these 3 tools (`assets/dashboard-gitpage.js:203,225` reads `v.frontier.head` and `v.frontier.verdict` from `wsreview.CheckpointStatus` / `CheckpointFrontier`).
- **Unified test wait criteria (`ai-docs/manuals/testing.md`):** Any new or modified Go tests MUST pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` (no raw `time.Sleep`/timers, no OS-only assumptions).

## Prior Decisions

- 067f367080 (2026-12-14, commit): "Fixes mismatch where ws/tickets.verify returned OK:true on invalid Route Facts values later rejected by tickets.sage_gate(landing: \"ready\")." — bearing: supports
- 261128-feat-ws-companion-soul-memory-and-pacing (2026-11-28, commit): "Placed new mood state machine and soul/envelope logic in dedicated files (companion_mood.go, companion_soul_prompt.go) to keep companion_phone.go and companion_director.go lean, with zero disk writes" — bearing: supports
- 260909-refactor-retire-spec-mental-model-layers (2026-09-10, commit): "The comment's job is to explain why Warnings never affect OK, and that reason is a property of the warning class, not of whichever producer happens to exist." — bearing: supports
- 260824-feat-review-watermark-ledger (2026-08-30, commit): "Line-scoped ParseLatest keeps the *last* regex match while scanning top to bottom, skipping any non-matching line (comments/banners/ unrelated edits) rather than stopping at the first hit" — bearing: constrains
- 260724-bug-ws-git-commit-verify-fails-on-staged-rename (2026-07-27, commit): "Advisory carrier is VerifyAdvisory{Kind, Text}, not the []string the ticket's Prior Art suggested \"for example\"." — bearing: constrains
- 261214-feat-mcp-schema-diet-foundation-and-cap-fixes (2026-12-14, Decisions): "**(70) Explicit \`@catalogReturn\` on all 6 \`@returnShape\` Tier 1 tools:** Of the 29 opaque Tier 1 tools, 23 carry \`@returnsGo\` (auto-derived by \`renderShallowShape\`) and 6 carry raw-TS \`@returnShape\`" — bearing: supports
- 261214-chore-mcp-schema-diet-tickets-review-agents (2026-12-14, Decisions): "**Per-namespace \`CatalogReturn\` opt-in (\`(70)\`, \`(74)\`, \`(76)\`):** Child 5 owns **7 opaque Tier 1 tools** (5 \`@returnsGo\` + 2 \`@returnShape\`): 3 in \`11_tickets_review_path.d.ts\`" — bearing: supports
- 261206-feat-ws-doc-go-struct-return-type-codegen (2026-12-06, commit): "Keep ReturnType, brief catalog, overview fields, and ws/do JSON format injection byte-identical; separate additive ReturnShape metadata documents all 87 generic tools." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/{wsdoc/tickets_verify.go,wsreview/ledger.go,wsdashboard/companion_soul_prompt.go,mcp/tools_generated.go}`, a narrow exported helper in `internal/mcp/toolgen` (`(4360)`), and new/updated `internal/mcp/*_test.go`; version files excluded per `(4361)` |
| scope.surface | cross-module | Wire JSON keys and `ws/doc` `ReturnShape` across `internal/wsdoc`, `internal/wsreview`, `internal/wsdashboard`, `internal/mcp` (`tools_generated.go`), and `internal/mcp/toolgen`; relies on the sibling-owned `0.56` minor boundary |
| scope.new_public_symbol | yes | One narrow exported helper in internal package `internal/mcp/toolgen` (`(4360)`) for the guard; otherwise only `json:` struct tags on existing `VerifyResult`/`VerifyFinding`/`VerifyAdvisory`, `wsreview.Entry`, and `CompanionRecallSnippet` |
| scope.new_type_contract | yes | T3 wire JSON key casing change (`tickets.verify`, `git.merge`, `companion.recall_memory` PascalCase -> `snake_case`), regenerated `ReturnShape` in `tools_generated.go`, and `0.56` minor-boundary alignment |
| scope.test_surface | existing | Existing `internal/mcp` return-shape and golden suites (`doc_return_shape_test.go`, `return_shape_struct_test.go`, `return_shape_bound_test.go`, `return_shape_git_worktree_test.go`, `return_shape_bound_hosts_test.go`, `tool_golden_test.go`) plus new guard and wire-key assertions in `internal/mcp/` |
| complexity.reuse_points | confirmed | Reuses `ws-toolgen` AST discovery (`internal/mcp/toolgen/return_fields.go`), `parseReturnShape`/`generatedToolCatalogEntries` (`internal/mcp/return_shape_validator_test.go`), and existing `ReturnShape` contract suites |
| complexity.side_effect_risk | moderate | Breaks wire JSON keys on 3 tools across minor versions (mitigated by `track/0.56` `SameMinor`/`daemon-minor-floor` T3 boundary); zero on-disk schema changes (`VerifyResult`, `wsreview.Entry`, `CompanionRecallSnippet` are in-memory only) |
| risk.correctness | moderate | Guard AST walker must match `encoding/json` and `toolgen` (`json:"-"`, anonymous embedded structs, `json:",omitempty"`, custom marshalers) across all 64 `@returnsGo` bindings and 92 `ReturnShape` entries without false positives or negatives |
| risk.fit | moderate | Spans `internal/wsdoc`, `internal/wsreview`, `internal/wsdashboard`, `internal/mcp`, `internal/mcp/toolgen`; depends on the `0.56` minor bump owned by `261214-feat-sessions-sqlite-store-and-retire-non-daemon-mcp` |
| risk.test | moderate | Requires `go generate` parity, explicit wire-JSON key assertions for the 3 tools, negative/self-check guard coverage, full `internal/mcp` `-race` suite, and `TestTestwaitRatchet`/`TestWindowsTestStaticGuards` |
| risk.security_or_contract | high | T3 old-version wire compatibility boundary (`0.55.x` vs `0.56`) requires `track/0.56` isolation, `SameMinor`/`daemon-minor-floor` alignment, and frozen legacy camelCase allowlist enforcement |

## Phases

### Phase 1: Tag all 3 `@returnsGo` return types as `snake_case`, regenerate `tools_generated.go`, and add the static `@returnsGo`/`ReturnShape` guard

- Add explicit lowercase `snake_case` `json:` struct tags (no `omitempty` additions on existing required/nullable fields) to:
  - `VerifyFinding`, `VerifyAdvisory`, and `VerifyResult` in `agents-plugin-tool/internal/wsdoc/tickets_verify.go:13-54`
  - `Entry` in `agents-plugin-tool/internal/wsreview/ledger.go:28-33`
  - `CompanionRecallSnippet` in `agents-plugin-tool/internal/wsdashboard/companion_soul_prompt.go:20-25`
- Regenerate `agents-plugin-tool/internal/mcp/tools_generated.go` via `go generate ./internal/mcp` and verify `git.merge`, `tickets.verify`, and `companion.recall_memory` `ReturnShape` definitions emit lowercase `snake_case` keys while `testdata/return-shapes/baseline.json` and `testdata/tools_golden.json` remain unchanged.
- Add explicit wire-JSON key assertions (if not already asserting key names) covering `tickets.verify` (`ok`, `findings`, `warnings`, `advisories`, `path`, `guardrail`, `message`, `kind`, `text`), `git.merge` (`review.frontier.{base,head,verdict,ref}`), and `companion.recall_memory` (`snippets[].{source,timestamp,content,tags}`). Build **populated** samples (non-nil `review.frontier`, non-empty `snippets[]`, and at least one entry each in `findings`/`warnings`/`advisories`): the zero-value structs marshaled by `return_shape_struct_test.go:36,48,58` leave `Frontier` and `Snippets` nil and never exercise the nested keys, and the `git.merge` handler sample in `return_shape_git_worktree_test.go:74` may not produce a frontier.
- Implement a static test guard in `agents-plugin-tool/internal/mcp/` (e.g., `TestReturnShapeJSONTagsAndSnakeCaseGuard` in `doc_return_shape_test.go` or a dedicated `return_shape_tag_guard_test.go`) that:
  1. Parses `toolsot/*.d.ts` `@returnsGo` declarations and traverses every reachable Go struct type through the narrow helper exported from `internal/mcp/toolgen` per `(4360)` (reusing `shapeExtractor`'s marshaler, `time.Time`/`json.RawMessage`, and non-`internal/` boundaries; platform-independent), failing if any JSON-emitted exported struct field lacks an explicit non-empty `json:"<name>..."` tag (other than `json:"-"` or untagged anonymous embedded structs).
  2. Parses every `ReturnShape` — and every non-empty `CatalogReturn` per `(4362)` — in `generatedToolCatalogEntries()` (covering both `@returnsGo` and `@returnShape` tools) and fails if any object field key does not match `^[a-z][a-z0-9_]*$` unless present in the frozen, shrinking-only legacy camelCase allowlist (`tracker.query`, `companion.act`, `companion.remember_soul`, `companion.remember_episode`), with zero PascalCase exemptions.
  3. Includes negative/self-check unit coverage (using synthetic Go AST / `ReturnShape` inputs or helper tests) proving missing `json:` tags, `json:",omitempty"`, PascalCase keys, and non-allowlisted camelCase keys are rejected.
- Do not edit version files (`cmd/ws-mcp/main.go`, `agents-plugin-wsflow/runtime.json`, plugin manifests, package assets): the `0.56` bump belongs to `261214-feat-sessions-sqlite-store-and-retire-non-daemon-mcp` per `(4361)`. Record in the Result whether the sibling's bump had already landed on `track/0.56`.
- **Verification:**
  - `cd agents-plugin-tool && go generate ./internal/mcp`
  - `cd agents-plugin-tool && go run ./cmd/ws-toolgen -check -in internal/mcp/toolsot -out internal/mcp/tools_generated.go`
  - `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 -run '^(TestDocReturnShapePreservesExistingSurfaces|TestDocReturnShapeBindings|TestDocBoardReturnShapeFlattening|TestDocReturnShapeJSONThroughHandler|TestReturnShapeStructContracts|TestReturnShapeBoundHandlers|TestReturnShapeExplicitContracts|TestToolsGoldenParity|TestReturnShapeJSONTagsAndSnakeCaseGuard)$' ./internal/mcp`
  - `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsdoc/... ./internal/wsreview/... ./internal/wsdashboard/... ./internal/mcp/toolgen/...` (plus full `internal/mcp` race suite via `ws/exec.locked` with `-timeout 40m` per `gotcha.mcp-race-timeout-40m`)
  - `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`

### Result (27b6105af6) - 2026-12-15

- Tagged five response structs and regenerated the three affected catalog rows.
  Comparing generated source with `39d5fde0e5` after exactly 17 key case
  changes produced byte-identical output. Field presence, nullability, stored
  formats, golden fixtures and version files are unchanged. The hosted CLI
  also encodes the verify result directly (`cmd/ws-mcp/hosted_cli.go:128-137,543-552`).
- `toolgen.CheckReturnJSONTags` reuses declaration parsing and the extractor's
  selected fields. Extraction panics become errors. Ordinary generation still
  supports implicit field names in synthetic fixtures. The guard checks all 64
  Go bindings, all 92 return shapes and nonempty catalog returns. Lead review
  I-1 was resolved by independently pinning the original 36 tool/key pairs,
  rejecting unused exemptions and testing substitutions, additions after
  reductions and permitted deletions. Correctness, performance and follow-up
  reviews have no outstanding findings.
- `go generate ./internal/mcp`, `ws-toolgen -check`, the ticket's focused MCP
  selector, both unified wait/Windows static guards and a temporary hosted CLI
  JSON smoke test passed. All 14 affected MCP checks passed under `-race`,
  including wire keys, handler contracts, golden and cross-surface parity.
  The revised guard passed again under `-race` after I-1. Zero warnings in
  these checks.
- Full `-race` passed for wsdoc, wsreview and toolgen. The dashboard run
  failed on two known base issues. It reported two data race warnings in
  companion fixtures writing `f.d.config` during startup (fixed separately
  in `fb0a1777f654` on `develop`) and Darwin process-table churn in both
  `TestLocksWithoutHistoryPersistsColdCompletions` cases (tracked by
  `261215-fix-wslock-darwin-churn-and-waiter-poisoning`). All four affected
  dashboard memory and wake tests passed under `-race`.
- The full MCP `-race -timeout 40m` run timed out during
  `TestWorktreeReleaseWaitsOutAnAcquire` with zero race warnings. Two earlier
  `TestExecReadOnlyConfine` lock deadline failures passed on targeted retry.
  The interrupted worktree test also passed in isolation. The remaining
  unrelated tests after it were unverified because the locked resumption
  exited 3 with the same Darwin process-table error before starting Go.
- The sibling version bump had not landed on local `track/0.56`
  (`39d5fde0e5`, `0.55.8-dev`) at verification. The approved T3 wire change
  depends on the sibling's 0.56 minor boundary before release.
