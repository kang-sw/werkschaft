---
title: "ws/doc 단일 도구 상세에 Go 구조체 기반 실제 반환 형태 노출 (toolgen AST 코드젠 · 맵/유니온 명시 선언)"
related:
  261203-feat-mcp-ts-sot-codegen-and-ws-doc: prior art — established the TypeScript SoT, toolgen, ToolCatalogEntry, and ws/doc this ticket extends
  261203-feat-mcp-ws-do-dsl-and-code-mode: prior art — ws/do auto-injects format json from ReturnType, which this ticket must leave unchanged
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 1b4f37f2bf83c836
completed: 2026-12-06
---

# ws/doc Single-Tool Return Shapes from Go Structs (toolgen AST Codegen plus Explicit Map/Union Declarations)

## Background

Owner dogfooding found that single-tool `ws/doc` inspection does not tell an
agent what a tool returns. The catalog `ReturnType` strings come verbatim from
the TypeScript SoT (`agents-plugin-tool/internal/mcp/toolsot/*.d.ts`, copied by
`toolgen` `(p *parser) function` into `ToolCatalogEntry.ReturnType`), and in
`internal/mcp/tools_generated.go` (166 tools) they break down as:

- 79 `Record<string, unknown>`, 7 `Record<string, unknown>[]`, 1
  `Record<string, unknown>[] | Record<string, unknown>` -> **87/166 (52.4%)
  generic records**.
- 70 `string`, 4 `string[]`.
- 5 explicit object literals (3.0%), e.g. the `session.call_user` alert result.

Agents therefore execute a tool just to discover response keys such as
`open_ask_ids` (`ConvBoardResponse`, `internal/wsdashboard/conv_companion.go:107-111`)
or `sessions[].mailbox`. Owner decision `(2627)=a` picks a hybrid: derive
return shapes from the Go types handlers actually serialize, at build time in
`toolgen`, and declare the remaining map/union payloads explicitly.

Sibling Track A compacted the existing single-tool text (redundant `schema:`
lines, `enum`, boilerplate `session_key`/`format` folded into a Common line)
and has landed on `develop` as merge `56ff80d40` ("compact single-tool ws/doc
text output losslessly"), touching only `internal/mcp/doc_tool.go` and
`doc_tool_test.go`. This ticket is Track B: it adds return shapes only, on top
of that compacted `formatDocDetail`.

### Census of the 87 generic-record tools (lead-verified against `tools_generated.go`)

- **54 (62.1%) serialize a named Go struct or slice of one** across
  `internal/mcp`, `wsdashboard`, `wsagent`, `wsgit`, `wsrationale`, `wsnote`,
  `wsmailbox`, `wsdoc`, `wsconvidx`:
  - studio (5): `std_list`, `unpack`, `inspect`, `preview`, `capture`
    (`StudioHost`: respectively `wsdashboard.CompanionStudioStdClip[]`, `CompanionStudioUnpackResult`, `CompanionStudioInspect`, `CompanionStudioPreviewResult`, `CompanionStudioCaptureResult`; `agents-plugin-tool/internal/mcp/studio_tools.go#L32-L38`)
  - config (2): `list`, `resolve_agent` (respectively `mcp.configListView`, `mcp.resolveAgentTierResult`; `agents-plugin-tool/internal/mcp/server_config.go#L129-L153`)
  - git (8): `status`, `diff`, `log`, `followups`, `merge_base`, `merge_plan`,
    `merge`, `commit` (`internal/mcp/server_dispatch_git_worktree.go`,
    `internal/wsgit/git_status.go`; respectively `mcp.gitStatusResult`, `wsgit.DiffResult`, `wsgit.LogResult`, `wsrationale.FollowupResult`, `wsgit.MergeBaseResult`, `mcp.mergePlanResult`, `mcp.implMergeResult`, `wsgit.CommitResult`; `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go`, `agents-plugin-tool/internal/mcp/git_merge_plan.go#L69-L77`)
  - worktree (4): `acquire`, `release`, `remove`, `list`
    (respectively `mcp.worktreeAcquireResult`, `worktreeReleaseResult`, `worktreeRemoveResult`, `worktreeListResult`; `agents-plugin-tool/internal/mcp/worktree_tools.go#L23-L46`, `agents-plugin-tool/internal/mcp/worktree_tools.go#L893-L899`, `agents-plugin-tool/internal/mcp/worktree_remove.go#L16-L22`, `agents-plugin-tool/internal/mcp/worktree_list.go#L19-L24`)
  - mailbox (4): `recv`, `workspace_peers`, `history`, `read`
    (recv: `wsmailbox.Envelope[]`, workspace_peers: `wsdashboard.SessionPeer[]`, history: `mcp.mailboxHistoryOut[]`, read: `mcp.mailboxReadOut`; `agents-plugin-tool/internal/mcp/mailbox_legend.go#L64-L65`, `agents-plugin-tool/internal/mcp/mailbox_workspace_peers.go#L20-L29`, `agents-plugin-tool/internal/mcp/mailbox_history.go#L159-L176`)
  - companion (4): `act`, `remember_soul`, `remember_episode`, `recall_memory` (respectively `wsdashboard.CompanionActResult`, `RememberSoulResult`, `CompanionEpisode`, `CompanionRecallResult`; `agents-plugin-tool/internal/mcp/companion_tools.go#L75-L85`, `agents-plugin-tool/internal/mcp/companion_tools.go#L407-L438`)
  - daemon (7): `curl`, `dom`, `ui`, `screenshot`, `request_permission`,
    `highlight`, `monitor` (`internal/mcp/daemon_tools.go`,
    `internal/wsdashboard/daemon_curl.go`; respectively `wsdashboard.DaemonCurlResponse`, `DaemonDOMSnapshot`, `DaemonUIResponse`, `DaemonScreenshotResponse`, `DaemonPermissionResult`, `DaemonHighlightResponse`, `DaemonMonitorStatus`; `agents-plugin-tool/internal/mcp/daemon_tools.go#L26-L33`, `agents-plugin-tool/internal/mcp/daemon_guide.go#L25-L28`)
  - conversation (7): `sessions`, `search`, `history`, `read`, `reveal`,
    `board`, `workspace` (`internal/wsdashboard/conv_host.go`,
    `conv_companion.go`; respectively `wsdashboard.ConvSessionsResponse`, `ConvSearchResponse`, `ConvHistoryResponse`, `ConvReadResponse`, `ConvRevealResponse`, `ConvBoardResponse`, `mcp.convWorkspacePeek`; `agents-plugin-tool/internal/mcp/conv_tools.go#L25-L32`, `agents-plugin-tool/internal/mcp/conv_tools_companion.go`)
  - agent (7): `spawn`, `spawn_playbook`, `interrupt`, `tiers`, `spawn_batch`,
    `grant`, `revoke` (`internal/mcp/agent_tools.go`, `agent_grant.go`,
    `internal/wsagent/agent_tools.go`; respectively `wsagent.AgentSpawnResult`, `AgentSpawnResult`, `AgentInterruptResult`, `AgentTiers`, `AgentBatchResult`, `AgentGrantResult`, `AgentRevokeResult`; `agents-plugin-tool/internal/mcp/agent_tools.go#L198-L247`, `agents-plugin-tool/internal/mcp/agent_playbook.go#L65-L75`, `agents-plugin-tool/internal/mcp/agent_batch.go#L115-L125`, `agents-plugin-tool/internal/mcp/agent_grant.go#L24-L56`)
  - other (6): `todo.read`, `rationale.query`, `note.write`, `review.marker`,
    `tickets.verify`, `session.roster` (`internal/mcp/session_state.go`,
    `server_git.go`, `session_hire.go`, `internal/wsrationale/format.go`,
    `internal/wsdoc/tickets_verify.go`; respectively `mcp.todoReadPayload`, `wsrationale.jsonResult`, `wsnote.Record[]`, `mcp.reviewMarkerJSON`, `wsdoc.VerifyResult`, `wsdashboard.SessionRosterRow[]`; `agents-plugin-tool/internal/mcp/session_state.go#L189-L189`, `agents-plugin-tool/internal/wsrationale/format.go#L111-L116`, `agents-plugin-tool/internal/mcp/note_tools.go#L225-L225`, `agents-plugin-tool/internal/mcp/server_git.go#L272-L278`, `agents-plugin-tool/internal/wsdoc/tickets_verify.go#L49-L75`, `agents-plugin-tool/internal/mcp/session_hire.go#L82-L82`)
- **7 (8.0%) serialize one of two anonymous structs**: the `compact` JSON
  wrapper (`internal/mcp/compaction.go:419-423`, embeds `wsagent.CompactResult`
  plus `warnings,omitempty`) and the deprecation response shared by
  `companion.phone_*` (4), `companion.delegate_work`, and `delegation.report`
  (`companionDeprecatedAliasResponse`, `internal/mcp/companion_tools.go:143-150`).
  Naming these two types lifts struct-backed coverage to **61/87 (70.1%)**.
- **15 (17.2%) build ad-hoc maps** (including `map[string]string` for the two ext.chat proposals and agent.collection_release; `agents-plugin-tool/internal/mcp/ext_chat_proposal.go#L92-L92`, `agents-plugin-tool/internal/mcp/agent_batch.go#L128-L132`): `runtime.read`,
  `session.children`, `git.resolve_impl_branch`, `studio.view_attachment`,
  `mailbox.lookup_peers`, `mailbox.recipients`, `session.request_hire`,
  `memo.add`, `memo.edit`, `memo.delete`, `daemon.tabs`,
  `ext.chat.propose_message`, `ext.chat.propose_reaction`,
  `agent.collection_release`, `wiki.update`.
- **11 (12.6%) return polymorphic / multi-branch payloads**: `config.get`,
  `config.tune`, `note.query`, `tracker.query`, `wiki.query`, `mailbox.send`,
  `tickets.query`, `tickets.index_init`, `tickets.acquire`, `tickets.release`,
  `agent.list`.
- **0** pass unconstrained external JSON through.

## Decisions

1. **Return shapes appear only in single-tool `ws/doc` detail; `ReturnType`
   and the brief catalog stay byte-identical** (owner brief, `(2627)=a`).
   A new generated field (working name `ToolCatalogEntry.ReturnShape`) carries
   the expanded shape; `ReturnType` keeps its current SoT text. Citation:
   `ReturnType` already feeds the session-boot brief catalog signature
   (`agents-plugin-tool/internal/mcp/tool_catalog.go#L277-L308` `catalogFunctionSignature`, `"): " + detail.ReturnType`),
   the `ws/doc` overview `return_type` field (`agents-plugin-tool/internal/mcp/doc_tool.go#L115-L115`),
   and `ws/do` JSON auto-injection (`internal/mcp/do_tool.go:32`, `ReturnType != "string"`).
   Rewriting it would bloat boot context and could flip auto-injection.
   Rejected: replacing `Record<string, unknown>` with the type name or literal
   in `ReturnType`.
2. **(2630) [technical] Bindings live in the TS SoT as a JSDoc tag over a
   separate Go manifest file.** A tag on the tool's declaration (working name
   `@returnsGo <pkg>.<Type>` / `<pkg>.<Type>[]` (with the explicit nullable-root
   exception in Decision 11), `<pkg>` an
   `internal/<pkg>` package name; `mcp` for the generated package itself)
   keeps the TS SoT the single source per `261203-feat-mcp-ts-sot-codegen-and-ws-doc`
   and follows the existing Go-expression tags (`@enumRef`, `@schemaRef`).
   Rejected: a standalone Go/JSON manifest — a second inventory that can drift
   from the 166 declarations.
3. **(2631) [technical] Extraction uses stdlib `go/parser` + `go/ast` with
   module-relative package resolution, over `go/types` with the `source`
   importer.** `toolgen` resolves `internal/<pkg>` directories from the module
   root (`agents-plugin-tool/go.mod`, module `github.com/kang-sw/devenv`),
   parses only the packages a binding (transitively) references, and walks
   struct fields. Rejected: `go/types` source importer — type-checks the
   transitive closure including third-party module-cache sources (slow,
   environment-dependent at `go generate` time); `golang.org/x/tools/go/packages`
   — adds a `go.mod` dependency the owner asked to avoid; runtime reflection —
   import cycle (`tool_catalog_test.go` imports `toolgen`; `toolgen` must not
   import `mcp`) and blind to unexported projection structs
   (`reviewMarkerJSON`, `internal/mcp/server_git.go:272`; `wsrationale.jsonResult`,
   `internal/wsrationale/format.go:111`).
4. **`encoding/json` fidelity rules (owner brief).** The extractor emits a
   TypeScript object type per serialized struct:
   - Field names from `json:"name"`, else the Go field name; skip `json:"-"`
     and unexported non-embedded fields.
   - Embedded structs (exported, unexported, or pointer) without a JSON name
     are flattened (`ConvBoardResponse` embeds `ConvPeekTarget`); an embedded
     struct with a JSON name is a nested field.
   - `omitempty` -> optional `name?:`. A pointer, slice, or map field without
     `omitempty` -> `T | null` (nil encodes as `null`; e.g. `VRM *companionStudioVRM`
     `json:"vrm"`, `internal/wsdashboard/companion_studio_tools.go:68`).
   - `,string` option -> `string`. `[]byte` -> `string` (base64).
     `map[K]V` -> `Record<string, V>`. Integer/float kinds -> `number`,
     `bool` -> `boolean`.
   - Special types: `time.Time` -> `string`, `time.Duration` -> `number`,
     `json.RawMessage` -> `unknown`; `any`/`interface{}`/other interfaces ->
     `unknown` (e.g. `indexVerbResult.Owner`, `internal/mcp/ticket_index.go:168`).
   - A type with a `MarshalJSON` method (value or pointer receiver, found in
     its package's AST; e.g. `wsagent.Record`, `internal/wsagent/record.go:354`)
     -> `unknown` with no field expansion; `MarshalText` -> `string`.
   - Any other type outside the module (stdlib or third-party) not listed
     above -> `unknown`.
5. **(2632) [technical] Named nested types render once as definitions,
   referenced by name, over inline expansion.** The `Returns:` block lists the
   root shape first, then each distinct named struct it reaches, so recursive
   types terminate and shared types are not repeated. Rejected: inline
   expansion with a depth cap — loses fields silently and duplicates shared
   types.
6. **(2633) [technical] Unsupported or ambiguous shapes fail generation over
   silently degrading,** matching toolgen's existing rule ("Unsupported syntax
   fails instead of silently degrading", `internal/mcp/toolgen/doc.go`).
   Failures: unresolved binding type, generic type parameters, an
   `encoding/json` field-name conflict at equal depth that Go resolves by
   dropping both. Deliberate `unknown` fallbacks (Decision 4) are not
   failures. Rejected: emitting `unknown` for every unresolvable case — hides
   a broken binding.
7. **(2634) [technical] The two anonymous structs become named unexported
   types with identical fields, tags, and order** (working names
   `compactJSONResult` in `compaction.go`, `companionDeprecatedAliasResult` in
   `companion_tools.go`). Field order and tags unchanged keeps the encoded
   bytes identical (T0). Rejected: special-casing anonymous struct literals in
   the extractor — needs handler-body analysis instead of a type binding.
8. **(2635) [technical] Map and polymorphic payloads are declared explicitly
   in the SoT (working tag `@returnShape <TS type text>`), not converted to
   structs.** Owner brief requires explicit declarations for maps/unions and
   no runtime payload mutation; converting a `map[string]any` to a struct
   reorders encoded keys (map keys sort, struct fields keep declaration
   order). Drift is caught by Phase 2's serialized-vs-documented contract
   tests. Rejected: struct conversion of the 15 map tools.
9. **(2636) [technical] JSON-mode metadata is one additive `returns` string
   field carrying the same TypeScript text as the text-mode `Returns:`
   block, over a JSON Schema `return_schema` object.** One emitter, one
   dialect; no current consumer needs JSON Schema. Existing `docDetailPayload`
   keys (`agents-plugin-tool/internal/mcp/doc_tool.go#L166-L178`) are untouched; the field is
   omitted for tools with no return shape.
10. **The `Returns:` block describes the `format: "json"` payload.** For tools
    with a `format` parameter the text-mode result is prose; the block heading
    states that the shape applies to JSON output, so agents do not expect keys
    in text output. Factual exception approved by the lead on 2026-12-06:
    `config.tune` scalar and structured-key writers retain their legacy unquoted
    text response even with `format: "json"`; only `agents.tier` emits a JSON
    object. Its explicit shape is `string | { ... }`; contract tests assert the
    actual text string directly rather than claiming it was decoded as JSON.
    Runtime payload bytes, `ReturnType`, and `ws/do` behavior remain unchanged.
11. **(2637) [technical] Nullability is uniform for fields and declared by the
    binding for the root.** Field level: every slice (including `[]byte`,
    rendered `string | null`), map, and pointer without `omitempty` gets
    `| null`, because `encoding/json` encodes a nil value of each as `null`.
    Root level: the shape renders exactly as the binding tag declares
    (`<Type>` or `<Type>[]`); the binding author asserts a non-nil root, and
    Phase 2's contract tests fail on an undeclared `null` root. Factual revision
    approved by the lead on 2026-12-06: empty `mailbox.recv` success already
    serializes as JSON `null` (`mailbox_tools.go:279/308`, `mailbox_legend.go:64`,
    `mailbox_tools.go:256`). Its binding alone declares
    `@returnsGo wsmailbox.Envelope[] | null`; the extractor accepts an explicit
    `| null` suffix and a contract test drives the actual empty handler.
    Runtime bytes, `ReturnType`, and `ws/do` behavior stay unchanged.
    Rejected: `| null` on every
    root slice — noisy and wrong for handlers that already return `[]T{}`;
    special-casing `[]byte` as never-null — contradicts `encoding/json`.
12. **(2638) [technical] Definition names use the bare Go type name,
    package-qualified (`<pkg>.<Type>`) only when two distinct types in one
    `Returns:` block share a name,** over always qualifying. Keeps the shipped
    text short (Constraints: shipped surface) while staying unambiguous and
    deterministic; a qualified pair is sorted by package path.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Compatibility Tier T0** (`ai-docs/manuals/release-compatibility.md`): additive
  `ws/doc` single-tool text and an additive JSON field; no existing JSON field
  removed or renamed, no handler runtime payload changed (Decision 7 keeps
  bytes identical), brief catalog and `ws/doc` overview unchanged.
- **No `mcp` import in `toolgen`**; `go.mod` gains no dependency for this work (existing dependencies: `agents-plugin-tool/go.mod#L5-L16`)
  (Decision 3).
- **Generation stays deterministic and offline**: only module sources under
  `agents-plugin-tool/internal/` are read; output is byte-stable across runs
  and platforms (sorted definitions, `/` path handling).
- **Shipped surface** (`ai-docs/manuals/shipped-surface-boundary.md`): the
  `Returns:` text ships to downstream agents; it contains only JSON keys and TS
  types, no project-specific prose or Go file paths.
- **Build on Track A (`56ff80d40` on `develop`):** branch implementation from
  a `develop` that contains it. Append the `Returns:` block after Track A's
  compacted parameter/Common output as a self-contained section; keep Track A's
  lossless-compaction goldens in `doc_tool_test.go` passing, changing them only
  by the appended block for bound tools.
- Out of scope: changing any tool's `ReturnType`, the brief catalog, the
  `ws/doc` overview, the 74 text/`string[]` tools, and the 5 tools that already
  declare explicit object literals.

## Prior Decisions

- a46d9261 (2026-12-03, commit): "Derive details and signatures from the visible definition; static metadata contributes only tier, brief and return type." — bearing: constrains
- 1e60d467 (2026-12-03, commit): "Use a pure-Go parser with explicit JSON metadata and live Go references instead of introducing a Node runtime or copying dynamic enum/schema values; generated maps and enum slices are fresh per call." — bearing: supports
- a4ef8668 (2026-12-04, commit): "Use the generated catalog ReturnType and format schema for JSON auto-injection; doc retains its declared string return unless JSON is explicitly requested." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/toolgen/, toolsot/*.d.ts, tool_catalog_types.go, tool_catalog.go, doc_tool.go, compaction.go, companion_tools.go; agents-plugin-tool/cmd/ws-toolgen/ |
| scope.surface | public-interface | ws/doc single-tool text and JSON returns metadata |
| scope.new_public_symbol | yes | Planned ToolCatalogEntry.ReturnShape and ToolCatalogDetail.ReturnShape fields |
| scope.new_type_contract | yes | Planned returns string and SoT binding/shape tags, Decisions 2 and 9 |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/tool_catalog_test.go, doc_tool_test.go, toolgen/toolgen_test.go; fixture files also planned |
| complexity.reuse_points | confirmed | Read toolgen.GenerateDir, ToolCatalogDetailForTool, catalogFunctionSignature, docDetailPayload and formatDocDetail at baseline 2a1625bf0 |
| complexity.side_effect_risk | moderate | Two handler projection types are renamed with byte-identical serialization required |
| risk.correctness | high | Recursive cross-package AST traversal must reproduce JSON embedding, omission and custom marshaling rules |
| risk.fit | moderate | New shape metadata must preserve existing catalog, visibility and format-injection mechanisms |
| risk.test | high | Serialized contract coverage spans 87 tools and multiple branch-dependent payloads |
| risk.security_or_contract | moderate | Public documentation additions must preserve authority filtering and existing response contracts |

## Phases

### Phase 1: toolgen Go-struct return extractor, 61 struct-backed bindings, and `Returns:` rendering

Goal: single-tool `ws/doc` shows real JSON keys for the 61 struct-backed tools.

- `toolgen`: parse the binding tag (Decision 2), locate the module root,
  extract shapes per Decisions 3-6, and emit `ReturnShape` into
  `ToolCatalogEntry` in `tools_generated.go`. Extend `toolgen/doc.go` with the
  new tag. `cmd/ws-toolgen` gains whatever root discovery it needs while
  keeping `-check`.
- `internal/mcp`: add `ReturnShape` to `ToolCatalogEntry` /
  `ToolCatalogDetail` (`tool_catalog_types.go`, `tool_catalog.go`); name the two
  anonymous structs (Decision 7); bind the 54 + 7 tools in `toolsot/*.d.ts`.
- `formatDocDetail` appends a `Returns (format: "json"):` block (or
  `Returns:` for tools without a `format` parameter) when `ReturnShape` is
  set (Decisions 5, 10). Brief catalog, overview, and JSON mode unchanged in
  this phase.

Verification:
- `toolgen` unit tests with fixture packages covering: embedded exported,
  unexported, and pointer structs; JSON-named embedded struct; `json:"-"`;
  unexported fields; `omitempty` vs nullable pointer/slice/map; `,string`;
  `[]byte`; `time.Time`, `time.Duration`, `json.RawMessage`; `any`; a
  `MarshalJSON` type; `MarshalText`; a recursive type; a `[]byte` field
  without `omitempty` (`string | null`, Decision 11); two same-named types
  from different packages (Decision 12); and failure cases
  (unresolved binding, generic type, equal-depth name conflict).
- Freshness: the existing `toolgen.GenerateDir("toolsot")` comparison in
  `tool_catalog_test.go` and `ws-toolgen -check` fail when a bound Go struct
  changes without regeneration (a test edits a fixture field and asserts a
  stale result).
- Golden tests: the brief catalog render and every `ReturnType` string are
  byte-identical before and after; `ws/doc` single-tool text for
  `conversation.board` lists `open_ask_ids?` together with the flattened
  `ConvPeekTarget` fields.
- Coverage assertion: exactly the 61 named tools carry a `ReturnShape`.
- Encoded bytes of the two renamed anonymous structs equal the pre-change
  bytes for a populated sample.
- `go test ./internal/mcp/... ./cmd/ws-toolgen/...` passes.

### Result (ee947eab) - 2026-12-06

Implemented in `7eba35de`, with review repairs in `4fca22df` and the
verification cleanup fix in `ee947eab`.

- Added lazy, offline module-relative AST extraction, deterministic root-first
  named definitions, JSON field dominance/embedding, custom marshaler handling,
  special types, recursion, collision namespaces, and explicit nullable roots.
  Unsupported/ambiguous bindings fail generation. No dependency or runtime
  reflection was added; `GenerateDir` and `ReturnType` remain unchanged.
- Added all 61 Go bindings and byte-identical named compact/deprecation wrappers.
  Single-tool text appends the return section after the existing compact detail.
  The exact-base fixture pins all 168 current tools' prior return strings,
  brief catalog, old detail fields, and old text; the historical census had 166.
- Lead-approved factual corrections: `conv.workspace` binds the actual
  `mcp.convWorkspacePeek`, and empty `mailbox.recv` explicitly declares
  `wsmailbox.Envelope[] | null`. Neither changes runtime bytes or the 61 count.
- Review fixed `omitempty` removal of reachable inner nulls. Compiled fixture
  declarations and actual JSON cover omitted outer pointers, nonnil pointers
  to nil slice/map/byte/pointer referents, and populated referents.

Verification:
- `go test -race -count=1 ./internal/mcp/toolgen ./cmd/ws-toolgen`: PASS
  (2.374s / 1.795s), including field-edit freshness and nullable boundaries.
- Affected MCP `-race` Doc/Catalog/Golden/Freshness/DoAutoInject/Compact/
  deprecated-alias coverage: PASS (29.112s).
- `GOOS=windows go vet ./internal/mcp/...`, `ws-toolgen -check`, and
  `git diff --check`: PASS. Authored code files are below 40,960 bytes,
  LF-only, with zero new `time.Sleep`/`time.After` calls.
- Full `go test -count=1 -timeout=30m ./internal/mcp/... ./cmd/ws-toolgen/...`
  completed in 22m32s: every feature assertion passed; its sole failure was
  pre-existing `TestHostedLiveUnservedDirStaysDirect` TempDir cleanup racing
  an in-flight direct snapshot. The test now joins existing effect completion
  channels before cleanup; `go test -race -count=1 ./internal/mcp -run
  ^TestHostedLive` passed (4.348s). The lead explicitly accepted this completed
  broad run plus focused repair verification on 2026-12-06 at 14:54:05Z and
  directed skipping the redundant broad rerun; that job was stopped.
- Package assets were generated with the canonical
  `scripts/generate-package-assets.py` prerequisite before the completed broad
  run; the earlier unprepared run's missing inventory and default timeout are
  not claimed as passes.

Independent exact-base review:
- Initial report `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/88212b12-01-findings.md`
  raised two Important findings; both were fixed.
- CLEAN feature re-review:
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/33ea9061-01-findings.md`.
- CLEAN final cleanup-delta review:
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/b8d9ddc0-01-findings.md`.
  Exact candidate range: `758bf92316f7c32413f503a32f7949faa85ab4d0..ee947eab5e3728b322d5fc971fcd21a094b96cb2`.

omitted: independent reviewer execution (worker-owned verification above);
redundant broad rerun skipped by explicit lead direction. No implementation
deliverables remain.

### Phase 2: explicit map/union return shapes, JSON-mode `returns`, and serialized-vs-documented contract tests

Depends on Phase 1 (`ReturnShape` field, rendering, extractor).

- Add `@returnShape` (Decision 8) and declare shapes for the 15 map tools and
  the 11 polymorphic tools, unions written as TS unions with a discriminating
  key where the handler has one.
- `docDetailPayload` gains the additive `returns` field (Decision 9).
- Contract tests in package `mcp`: for every tool with a `ReturnShape`
  (all 87), drive the handler (or its result builder) with representative
  inputs, decode the JSON result, and assert every emitted key is documented,
  every required documented key is present, and value kinds match (object,
  array, string, number, boolean, null). Each union branch is exercised.
  For the approved legacy `config.tune` exception (Decision 10), assert the
  actual plain-text branch directly against `string`; decode only its JSON
  object branch.

Verification:
- Coverage assertion: all 87 formerly generic tools carry a `ReturnShape`.
- Contract tests pass; a test-only extra map key makes the relevant contract
  test fail.
- `ws/doc` JSON mode includes `returns` only for shaped tools, and every
  pre-existing key is unchanged (golden).

### Result (ee947eab) - 2026-12-06

- Added 26 explicit map/union declarations, for exactly 87 shaped tools
  (61 Go-backed plus 26 explicit). JSON detail includes `returns` only when a
  shape exists; the text and JSON forms use the same generated metadata.
- All 87 tools now have actual successful handler or production result-builder
  contract samples. The exact 61 Go-bound census, populated nested data, every
  root union branch, and all lease status alternatives are checked. Zero and
  populated production-type samples remain supplemental field coverage.
  Negative checks reject extra emitted keys, missing required fields, and
  wrong kinds; an actual `runtimeInfo` map mutation proves drift detection.
- Lead-approved `config.tune` exception documents its existing plain-text
  branch as `string | { ... }`, testing the actual text directly. Empty,
  populated, and drained `mailbox.recv` handlers prove the nullable root.
- T0: prior JSON keys and the overview remain unchanged
  (`doc_tool.go:95-128,168-186`); `ReturnType` still exclusively drives brief
  signatures and `ws/do` auto-injection (`tool_catalog.go:277-308`,
  unchanged `do_tool.go:38-40,62-67`). Wrapper byte-parity tests pass.

Verification:
- `go test -race ./internal/mcp -run ^TestReturnShape -count=1`: PASS
  (15.826s), including all 87 handler/builder contracts, all root branches,
  wrapper byte parity, actual mailbox nil roots, and negative validation.
- Exact-base brief/168-return-string/old-JSON/text-prefix goldens, conditional
  `returns` handler tests, and overview preservation pass in the affected race
  suite. Windows vet, generator freshness, and source constraints pass as
  recorded in Phase 1.
- Independent reviews are CLEAN at `4fca22df` and `ee947eab`; report paths
  and the explicitly accepted broad-suite cleanup exception are recorded in
  Phase 1.

decisions: retain the three lead-approved factual corrections without runtime
payload changes. unresolved: none. omitted: none beyond Phase 1's stated
verification provenance and explicitly skipped redundant rerun.
